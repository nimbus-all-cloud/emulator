// Package plugins loads and adapts versioned out-of-process Nimbus services.
package plugins

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/nimbus-all-cloud/emulator/pkg/cloudctx"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
	pluginv1 "github.com/nimbus-all-cloud/emulator/sdk/plugin/v1"
)

const (
	ConfigAPIVersion = "nimbus.plugins/v1"
	maxConfigBytes   = 1 << 20
	maxRequestBytes  = 16 << 20
)

// FileConfig is the document referenced by NIMBUS_PLUGIN_CONFIG.
type FileConfig struct {
	APIVersion string         `json:"api_version"`
	Plugins    []PluginConfig `json:"plugins"`
}

// PluginConfig describes one gRPC endpoint. Provider/service are optional
// expectations used to pin the remote identity.
type PluginConfig struct {
	Name       string `json:"name,omitempty"`
	Provider   string `json:"provider,omitempty"`
	Service    string `json:"service,omitempty"`
	Endpoint   string `json:"endpoint"`
	Required   *bool  `json:"required,omitempty"`
	Insecure   bool   `json:"insecure,omitempty"`
	ServerName string `json:"server_name,omitempty"`
	CAFile     string `json:"ca_file,omitempty"`
	TimeoutMS  int    `json:"timeout_ms,omitempty"`
}

func (c PluginConfig) required() bool {
	return c.Required == nil || *c.Required
}

func (c PluginConfig) timeout() time.Duration {
	if c.TimeoutMS < 1 {
		return 5 * time.Second
	}
	if c.TimeoutMS > 30000 {
		return 30 * time.Second
	}
	return time.Duration(c.TimeoutMS) * time.Millisecond
}

// Manager owns remote connections and the registered gateway adapters.
type Manager struct {
	services []gateway.Service
	conns    []*grpc.ClientConn
	logger   *slog.Logger
}

// LoadFromEnv loads NIMBUS_PLUGIN_CONFIG. An unset value is a no-op.
func LoadFromEnv(logger *slog.Logger) (*Manager, error) {
	path := strings.TrimSpace(os.Getenv("NIMBUS_PLUGIN_CONFIG"))
	if path == "" {
		return &Manager{logger: loggerOrDefault(logger)}, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open plugin config: %w", err)
	}
	defer file.Close()
	decoder := json.NewDecoder(io.LimitReader(file, maxConfigBytes+1))
	decoder.DisallowUnknownFields()
	var config FileConfig
	if err := decoder.Decode(&config); err != nil {
		return nil, fmt.Errorf("decode plugin config: %w", err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return nil, err
	}
	return Load(context.Background(), config, logger)
}

func ensureJSONEOF(decoder *json.Decoder) error {
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("plugin config must contain one JSON object")
		}
		return fmt.Errorf("decode plugin config: %w", err)
	}
	return nil
}

// Load connects to all configured plugins and validates their manifests.
func Load(ctx context.Context, config FileConfig, logger *slog.Logger) (*Manager, error) {
	manager := &Manager{logger: loggerOrDefault(logger)}
	if config.APIVersion != ConfigAPIVersion {
		return nil, fmt.Errorf("plugin config api_version must be %q", ConfigAPIVersion)
	}
	seen := map[string]bool{}
	for index, item := range config.Plugins {
		service, conn, err := loadOne(ctx, item, manager.logger)
		if err != nil {
			if !item.required() {
				manager.logger.Warn("nimbus: optional plugin unavailable", "index", index, "err", safePluginError(err))
				continue
			}
			manager.Close()
			return nil, fmt.Errorf("load required plugin %d: %w", index, err)
		}
		key := service.Provider() + "/" + service.Name()
		if seen[key] {
			_ = conn.Close()
			manager.Close()
			return nil, fmt.Errorf("duplicate plugin service %s", key)
		}
		seen[key] = true
		manager.services = append(manager.services, service)
		manager.conns = append(manager.conns, conn)
	}
	return manager, nil
}

func loggerOrDefault(logger *slog.Logger) *slog.Logger {
	if logger != nil {
		return logger
	}
	return slog.Default()
}

func loadOne(parent context.Context, config PluginConfig, logger *slog.Logger) (*remoteService, *grpc.ClientConn, error) {
	if strings.TrimSpace(config.Endpoint) == "" || strings.ContainsAny(config.Endpoint, "\r\n") {
		return nil, nil, errors.New("endpoint is required")
	}
	transport, err := transportCredentials(config)
	if err != nil {
		return nil, nil, err
	}
	conn, err := grpc.NewClient(config.Endpoint, grpc.WithTransportCredentials(transport))
	if err != nil {
		return nil, nil, fmt.Errorf("create gRPC client: %w", err)
	}
	client := pluginv1.NewPluginClient(conn)
	ctx, cancel := context.WithTimeout(parent, config.timeout())
	defer cancel()
	manifest, err := client.Manifest(ctx, grpc.WaitForReady(true))
	if err != nil {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("read manifest: %w", err)
	}
	if config.Name != "" && config.Name != manifest.Name {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("manifest name %q does not match pinned name", manifest.Name)
	}
	if config.Provider != "" && config.Provider != manifest.Provider {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("manifest provider %q does not match pinned provider", manifest.Provider)
	}
	if config.Service != "" && config.Service != manifest.Service {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("manifest service %q does not match pinned service", manifest.Service)
	}
	if (manifest.Provider == "azure" || manifest.Provider == "gcp") && len(manifest.Routes) == 0 {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("%s plugins must declare at least one route", manifest.Provider)
	}
	return &remoteService{
		manifest: manifest, client: client, timeout: config.timeout(), logger: logger,
		customProvider: manifest.Provider != "aws" && manifest.Provider != "azure" && manifest.Provider != "gcp",
	}, conn, nil
}

func transportCredentials(config PluginConfig) (credentials.TransportCredentials, error) {
	if config.Insecure {
		if !localEndpoint(config.Endpoint) {
			return nil, errors.New("insecure plugins are restricted to loopback or Unix endpoints")
		}
		return insecure.NewCredentials(), nil
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: strings.TrimSpace(config.ServerName)}
	if config.CAFile != "" {
		raw, err := os.ReadFile(filepath.Clean(config.CAFile))
		if err != nil {
			return nil, fmt.Errorf("read plugin CA: %w", err)
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(raw) {
			return nil, errors.New("plugin CA contains no certificates")
		}
		tlsConfig.RootCAs = roots
	}
	return credentials.NewTLS(tlsConfig), nil
}

func localEndpoint(endpoint string) bool {
	lower := strings.ToLower(strings.TrimSpace(endpoint))
	if strings.HasPrefix(lower, "unix:") || strings.HasPrefix(lower, "passthrough:///unix:") {
		return true
	}
	candidate := strings.TrimPrefix(lower, "dns:///")
	candidate = strings.TrimPrefix(candidate, "passthrough:///")
	if parsed, err := url.Parse(candidate); err == nil && parsed.Host != "" {
		candidate = parsed.Host
	}
	host, _, err := net.SplitHostPort(candidate)
	if err != nil {
		host = candidate
	}
	host = strings.Trim(host, "[]")
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func safePluginError(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	if len(message) > 512 {
		message = message[:512]
	}
	return strings.ReplaceAll(strings.ReplaceAll(message, "\r", " "), "\n", " ")
}

// Services returns a copy of all successfully loaded plugin services.
func (m *Manager) Services() []gateway.Service {
	if m == nil {
		return nil
	}
	return append([]gateway.Service(nil), m.services...)
}

// Close releases every plugin connection.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	for _, conn := range m.conns {
		_ = conn.Close()
	}
	m.conns = nil
}

type remoteService struct {
	manifest       pluginv1.Manifest
	client         pluginv1.Client
	timeout        time.Duration
	logger         *slog.Logger
	customProvider bool
}

func (s *remoteService) Provider() string           { return s.manifest.Provider }
func (s *remoteService) Name() string               { return s.manifest.Service }
func (s *remoteService) Migrations() []db.Migration { return nil }

func (s *remoteService) RegisterHTTP(mux *http.ServeMux) {
	if s.customProvider {
		base := "/" + s.manifest.Service
		mux.HandleFunc(base, s.handleHTTP)
		mux.HandleFunc(base+"/{path...}", s.handleHTTP)
		return
	}
	if len(s.manifest.Routes) == 0 {
		mux.HandleFunc("/", s.handleHTTP)
		return
	}
	for _, route := range s.manifest.Routes {
		if route == "/" {
			mux.HandleFunc("/", s.handleHTTP)
			continue
		}
		base := strings.TrimSuffix(route, "/")
		mux.HandleFunc(base, s.handleHTTP)
		mux.HandleFunc(base+"/{path...}", s.handleHTTP)
	}
}

func (s *remoteService) handleHTTP(w http.ResponseWriter, request *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, request.Body, maxRequestBytes))
	if err != nil {
		http.Error(w, `{"error":"plugin request body is too large"}`, http.StatusRequestEntityTooLarge)
		return
	}
	path := request.URL.Path
	if s.customProvider {
		base := "/" + s.manifest.Service
		path = strings.TrimPrefix(path, base)
		if path == "" {
			path = "/"
		}
	}
	ctx, cancel := context.WithTimeout(request.Context(), s.timeout)
	defer cancel()
	response, err := s.client.Handle(ctx, pluginv1.Request{
		Method: request.Method, Path: path, RawQuery: request.URL.RawQuery,
		Headers: copyHeaders(request.Header), Body: body,
		Workspace: workspacectx.From(request.Context()),
		Region:    cloudctx.Region(request.Context(), "local-1"),
		Partition: cloudctx.Partition(request.Context(), s.manifest.Provider),
	})
	if err != nil {
		s.logger.Warn("nimbus: plugin request failed", "provider", s.Provider(), "service", s.Name(), "err", safePluginError(err))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, `{"error":"plugin unavailable","provider":"`+s.Provider()+`","service":"`+s.Name()+`"}`)
		return
	}
	for name, values := range response.Headers {
		if hopByHopHeader(name) {
			continue
		}
		for _, value := range values {
			w.Header().Add(name, value)
		}
	}
	w.Header().Set("X-Nimbus-Plugin", s.manifest.Name+"@"+s.manifest.Version)
	w.Header().Del("Content-Length")
	w.WriteHeader(response.Status)
	_, _ = w.Write(response.Body)
}

func copyHeaders(input http.Header) map[string][]string {
	output := map[string][]string{}
	for name, values := range input {
		if hopByHopHeader(name) || strings.EqualFold(name, "Authorization") ||
			strings.EqualFold(name, workspacectx.TokenHeader) {
			continue
		}
		output[name] = append([]string(nil), values...)
	}
	return output
}

func hopByHopHeader(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "connection", "proxy-connection", "keep-alive", "proxy-authenticate",
		"proxy-authorization", "te", "trailer", "transfer-encoding", "upgrade":
		return true
	default:
		return false
	}
}

// Metadata returns a JSON-safe, secret-free view for diagnostics.
func (m *Manager) Metadata() []map[string]any {
	output := []map[string]any{}
	if m == nil {
		return output
	}
	for _, service := range m.services {
		remote := service.(*remoteService)
		output = append(output, map[string]any{
			"name": remote.manifest.Name, "provider": remote.Provider(),
			"service": remote.Name(), "version": remote.manifest.Version,
			"api_version":  remote.manifest.APIVersion,
			"routes":       append([]string(nil), remote.manifest.Routes...),
			"capabilities": append([]string(nil), remote.manifest.Capabilities...),
			"timeout_ms":   strconv.FormatInt(remote.timeout.Milliseconds(), 10),
		})
	}
	return output
}
