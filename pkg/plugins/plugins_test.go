package plugins

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"google.golang.org/grpc"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	pluginv1 "github.com/nimbus-all-cloud/emulator/sdk/plugin/v1"
)

type recordingPlugin struct {
	mu      sync.Mutex
	request pluginv1.Request
}

func (*recordingPlugin) Manifest(context.Context) (pluginv1.Manifest, error) {
	return pluginv1.Manifest{
		APIVersion: pluginv1.APIVersion, Name: "ledger-plugin", Provider: "acme",
		Service: "ledger", Version: "1.0.0", Capabilities: []string{"http"},
	}, nil
}

func (p *recordingPlugin) Handle(_ context.Context, request pluginv1.Request) (pluginv1.Response, error) {
	p.mu.Lock()
	p.request = request
	p.mu.Unlock()
	return pluginv1.Response{
		Status:  http.StatusCreated,
		Headers: map[string][]string{"Content-Type": {"application/json"}},
		Body:    []byte(`{"ok":true}`),
	}, nil
}

func startPlugin(t *testing.T, handler pluginv1.Handler) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	pluginv1.RegisterPluginServer(server, handler)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return listener.Addr().String()
}

func TestRemotePluginCustomProviderRouting(t *testing.T) {
	plugin := &recordingPlugin{}
	endpoint := startPlugin(t, plugin)
	manager, err := Load(context.Background(), FileConfig{
		APIVersion: ConfigAPIVersion,
		Plugins:    []PluginConfig{{Endpoint: endpoint, Insecure: true}},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	if len(manager.Services()) != 1 {
		t.Fatalf("services = %d", len(manager.Services()))
	}

	store, err := db.Open(db.Config{SQLitePath: filepath.Join(t.TempDir(), "plugins.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.ApplyMigrations(nil); err != nil {
		t.Fatal(err)
	}
	router := gateway.NewRouter(gateway.Deps{
		Store: store, Config: gateway.Config{DefaultRegion: "local-1"},
	})
	router.RegisterHTTP(manager.Services()[0])
	request := httptest.NewRequest(http.MethodPost, "/acme/ledger/entries?dry_run=1", strings.NewReader("entry"))
	request.Header.Set("Authorization", "Bearer must-not-cross-plugin-boundary")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusCreated || !strings.Contains(response.Body.String(), `"ok":true`) {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
	if response.Header().Get("X-Nimbus-Plugin") != "ledger-plugin@1.0.0" {
		t.Fatalf("plugin header = %q", response.Header().Get("X-Nimbus-Plugin"))
	}
	plugin.mu.Lock()
	forwarded := plugin.request
	plugin.mu.Unlock()
	if forwarded.Path != "/entries" || forwarded.RawQuery != "dry_run=1" ||
		forwarded.Region != "local-1" || forwarded.Partition != "acme" {
		t.Fatalf("forwarded request = %#v", forwarded)
	}
	if _, leaked := forwarded.Headers["Authorization"]; leaked {
		t.Fatal("authorization leaked to plugin")
	}
}

func TestPluginConfigSecurityAndOptionalFailure(t *testing.T) {
	if _, err := transportCredentials(PluginConfig{Endpoint: "plugins.example.com:443", Insecure: true}); err == nil {
		t.Fatal("remote insecure endpoint accepted")
	}
	required := false
	manager, err := Load(context.Background(), FileConfig{
		APIVersion: ConfigAPIVersion,
		Plugins: []PluginConfig{{
			Endpoint: "127.0.0.1:1", Insecure: true, Required: &required, TimeoutMS: 10,
		}},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if len(manager.Services()) != 0 {
		t.Fatalf("optional unavailable plugin registered: %d", len(manager.Services()))
	}
}

func TestPluginManifestPinning(t *testing.T) {
	endpoint := startPlugin(t, &recordingPlugin{})
	_, err := Load(context.Background(), FileConfig{
		APIVersion: ConfigAPIVersion,
		Plugins: []PluginConfig{{
			Endpoint: endpoint, Insecure: true, Provider: "other",
		}},
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "pinned provider") {
		t.Fatalf("pin mismatch error = %v", err)
	}
}
