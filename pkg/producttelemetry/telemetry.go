// Package producttelemetry implements strictly opt-in, privacy-bounded Nimbus
// product usage reporting. It is intentionally separate from Prometheus and
// OpenTelemetry operational observability.
package producttelemetry

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	EnvEnabled  = "NIMBUS_USAGE_TELEMETRY"
	EnvEndpoint = "NIMBUS_USAGE_TELEMETRY_ENDPOINT"
	EnvInterval = "NIMBUS_USAGE_TELEMETRY_INTERVAL"
	EnvToken    = "NIMBUS_USAGE_TELEMETRY_TOKEN"

	defaultInterval = 24 * time.Hour
	minimumInterval = 5 * time.Minute
	maximumInterval = 7 * 24 * time.Hour
)

type Config struct {
	Enabled  bool
	Endpoint string
	Interval time.Duration
	Token    string
}

type Payload struct {
	SchemaVersion    int               `json:"schema_version"`
	Event            string            `json:"event"`
	SessionID        string            `json:"session_id"`
	NimbusVersion    string            `json:"nimbus_version"`
	RuntimeOS        string            `json:"runtime_os"`
	RuntimeArch      string            `json:"runtime_arch"`
	PeriodStartedAt  string            `json:"period_started_at"`
	SentAt           string            `json:"sent_at"`
	UptimeSeconds    int64             `json:"uptime_seconds"`
	ProviderRequests map[string]uint64 `json:"provider_requests"`
	FeatureUses      map[string]uint64 `json:"feature_uses"`
}

type Status struct {
	Enabled        bool     `json:"enabled"`
	Destination    string   `json:"destination,omitempty"`
	Interval       string   `json:"interval"`
	LastSentAt     string   `json:"last_sent_at,omitempty"`
	LastError      string   `json:"last_error,omitempty"`
	DataPolicy     []string `json:"data_policy"`
	CurrentPreview Payload  `json:"current_preview"`
}

type Manager struct {
	config    Config
	endpoint  *url.URL
	version   string
	logger    *slog.Logger
	client    *http.Client
	started   time.Time
	period    time.Time
	sessionID string

	mu        sync.Mutex
	providers map[string]uint64
	features  map[string]uint64
	lastSent  time.Time
	lastError string

	startOnce sync.Once
	closeOnce sync.Once
	done      chan struct{}
}

func ConfigFromEnv() (Config, error) {
	enabled, err := parseOptIn(os.Getenv(EnvEnabled))
	if err != nil {
		return Config{}, err
	}
	config := Config{Enabled: enabled, Endpoint: strings.TrimSpace(os.Getenv(EnvEndpoint)), Token: strings.TrimSpace(os.Getenv(EnvToken)), Interval: defaultInterval}
	if raw := strings.TrimSpace(os.Getenv(EnvInterval)); raw != "" {
		interval, parseErr := time.ParseDuration(raw)
		if parseErr != nil || interval < minimumInterval || interval > maximumInterval {
			return Config{}, fmt.Errorf("%s must be between %s and %s", EnvInterval, minimumInterval, maximumInterval)
		}
		config.Interval = interval
	}
	return config, nil
}

func parseOptIn(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "0", "false", "no", "off":
		return false, nil
	case "1", "true", "yes", "on":
		return true, nil
	default:
		return false, fmt.Errorf("%s must be a boolean", EnvEnabled)
	}
}

func NewFromEnv(logger *slog.Logger, version string) (*Manager, error) {
	config, err := ConfigFromEnv()
	if err != nil {
		return nil, err
	}
	return New(config, logger, version)
}

func New(config Config, logger *slog.Logger, version string) (*Manager, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if config.Interval == 0 {
		config.Interval = defaultInterval
	}
	var endpoint *url.URL
	if config.Enabled {
		if strings.TrimSpace(config.Endpoint) == "" {
			return nil, fmt.Errorf("%s is required when %s is enabled", EnvEndpoint, EnvEnabled)
		}
		parsed, err := url.Parse(config.Endpoint)
		if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
			return nil, fmt.Errorf("%s must be an absolute HTTPS URL without userinfo or fragment", EnvEndpoint)
		}
		if parsed.Scheme != "https" && !(parsed.Scheme == "http" && loopbackHost(parsed.Hostname())) {
			return nil, fmt.Errorf("%s must use HTTPS (HTTP is accepted only for loopback testing)", EnvEndpoint)
		}
		endpoint = parsed
	}
	now := time.Now().UTC()
	return &Manager{
		config: config, endpoint: endpoint, version: version, logger: logger,
		client:  &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		started: now, period: now, sessionID: randomSessionID(),
		providers: map[string]uint64{}, features: map[string]uint64{}, done: make(chan struct{}),
	}, nil
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func randomSessionID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return "session_" + hex.EncodeToString(raw[:])
	}
	return fmt.Sprintf("session_%d", time.Now().UnixNano())
}

func (m *Manager) Enabled() bool { return m != nil && m.config.Enabled }

func (m *Manager) Start() {
	if !m.Enabled() {
		return
	}
	m.startOnce.Do(func() { go m.run() })
}

func (m *Manager) run() {
	ticker := time.NewTicker(m.config.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-m.done:
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			if err := m.Flush(ctx); err != nil && m.logger != nil {
				m.logger.Debug("product usage telemetry delivery failed", "err", err)
			}
			cancel()
		}
	}
}

func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.closeOnce.Do(func() { close(m.done) })
}

// ObserveProvider records only one of the three built-in provider labels;
// plugin provider names are aggregated as "custom" to avoid disclosure.
func (m *Manager) ObserveProvider(provider, _ string, _ string, _ int, _ time.Duration) {
	if !m.Enabled() {
		return
	}
	switch provider {
	case "aws", "azure", "gcp":
	default:
		provider = "custom"
	}
	m.mu.Lock()
	m.providers[provider]++
	m.mu.Unlock()
}

func featureCategory(path string) string {
	for _, entry := range []struct{ prefix, category string }{
		{"/api/v1/marketplace", "marketplace"}, {"/api/v1/terraform", "terraform"},
		{"/api/v1/sessions", "test_sessions"}, {"/api/v1/chaos", "chaos"},
		{"/api/v1/workspaces", "workspaces"}, {"/api/v1/pods", "state_pods"},
		{"/api/v1/fidelity", "fidelity"}, {"/api/v1/governance", "governance"},
		{"/api/v1/events", "events"}, {"/api/v1/webhooks", "webhooks"},
		{"/api/v1/mocks", "openapi_mocks"}, {"/dashboard", "dashboard"},
	} {
		if path == entry.prefix || strings.HasPrefix(path, entry.prefix+"/") {
			return entry.category
		}
	}
	return ""
}

func (m *Manager) Middleware(next http.Handler) http.Handler {
	if !m.Enabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if category := featureCategory(request.URL.Path); category != "" {
			m.mu.Lock()
			m.features[category]++
			m.mu.Unlock()
		}
		next.ServeHTTP(w, request)
	})
}

func cloneCounts(source map[string]uint64) map[string]uint64 {
	result := make(map[string]uint64, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func (m *Manager) payload(now time.Time) Payload {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Payload{
		SchemaVersion: 1, Event: "usage_snapshot", SessionID: m.sessionID,
		NimbusVersion: m.version, RuntimeOS: runtime.GOOS, RuntimeArch: runtime.GOARCH,
		PeriodStartedAt: m.period.Format(time.RFC3339), SentAt: now.UTC().Format(time.RFC3339),
		UptimeSeconds:    int64(now.Sub(m.started).Seconds()),
		ProviderRequests: cloneCounts(m.providers), FeatureUses: cloneCounts(m.features),
	}
}

func (m *Manager) Flush(ctx context.Context) error {
	if !m.Enabled() {
		return errors.New("product usage telemetry is disabled")
	}
	now := time.Now().UTC()
	payload := m.payload(now)
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, m.endpoint.String(), bytes.NewReader(raw))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "Nimbus/"+m.version+" anonymous-usage")
	if m.config.Token != "" {
		request.Header.Set("Authorization", "Bearer "+m.config.Token)
	}
	response, err := m.client.Do(request)
	if err != nil {
		m.recordDelivery(time.Time{}, "delivery failed")
		return fmt.Errorf("deliver anonymized product telemetry: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		m.recordDelivery(time.Time{}, fmt.Sprintf("collector returned HTTP %d", response.StatusCode))
		return fmt.Errorf("product telemetry collector returned HTTP %d", response.StatusCode)
	}
	m.mu.Lock()
	for key, value := range payload.ProviderRequests {
		if m.providers[key] <= value {
			delete(m.providers, key)
		} else {
			m.providers[key] -= value
		}
	}
	for key, value := range payload.FeatureUses {
		if m.features[key] <= value {
			delete(m.features, key)
		} else {
			m.features[key] -= value
		}
	}
	m.period, m.lastSent, m.lastError = now, now, ""
	m.mu.Unlock()
	return nil
}

func (m *Manager) recordDelivery(sent time.Time, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !sent.IsZero() {
		m.lastSent = sent
	}
	m.lastError = message
}

func (m *Manager) Status() Status {
	now := time.Now().UTC()
	status := Status{
		Enabled: m.Enabled(), Interval: m.config.Interval.String(), CurrentPreview: m.payload(now),
		DataPolicy: []string{
			"aggregate built-in cloud request counts",
			"aggregate fixed-category feature usage counts",
			"Nimbus version and broad runtime OS/architecture",
			"ephemeral per-process random session identifier",
			"never request paths, payloads, resource names, workspaces, users, credentials, IP addresses, or hostnames",
		},
	}
	if m.endpoint != nil {
		status.Destination = m.endpoint.Scheme + "://" + m.endpoint.Host
	}
	m.mu.Lock()
	if !m.lastSent.IsZero() {
		status.LastSentAt = m.lastSent.Format(time.RFC3339)
	}
	status.LastError = m.lastError
	m.mu.Unlock()
	sort.Strings(status.DataPolicy)
	return status
}
