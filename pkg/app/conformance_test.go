package app_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/app"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/featuregate"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

func startConformanceApp(t *testing.T, publicEnabled, authEnabled bool) string {
	t.Helper()
	if authEnabled {
		t.Setenv("NIMBUS_AUTH", "1")
		t.Setenv("NIMBUS_ADMIN_PASSWORD", "conformance-test-admin-password")
	} else {
		t.Setenv("NIMBUS_AUTH", "0")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	application, err := app.New(app.Options{
		Gateway: gateway.Config{Port: fmt.Sprintf("%d", listener.Addr().(*net.TCPAddr).Port), DefaultRegion: "us-east-1"},
		DB:      db.Config{SQLitePath: filepath.Join(t.TempDir(), "nimbus.db")},
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Features: featuregate.Static(map[featuregate.Key]bool{
			featuregate.PublicConformancePortal: publicEnabled,
		}),
	})
	if err != nil {
		listener.Close()
		t.Fatal(err)
	}
	go func() { _ = application.ListenAndServe(listener) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = application.Shutdown(ctx)
	})
	return "http://" + listener.Addr().String()
}

func TestPublicConformanceRoutesAreAnonymousAndFlagGated(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("enabled=%v", enabled), func(t *testing.T) {
			base := startConformanceApp(t, enabled, true)
			for _, path := range []string{"/api/v1/public/conformance/scores", "/api/v1/public/conformance/scores/history"} {
				response, err := http.Get(base + path)
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(response.Body)
				response.Body.Close()
				want := http.StatusNotFound
				if enabled {
					want = http.StatusOK
				}
				if response.StatusCode != want {
					t.Fatalf("anonymous GET %s status=%d body=%s", path, response.StatusCode, body)
				}
			}
			if enabled {
				response, err := http.Get(base + "/conformance")
				if err != nil {
					t.Fatal(err)
				}
				response.Body.Close()
				if response.StatusCode != http.StatusOK {
					t.Fatalf("standalone public page status=%d", response.StatusCode)
				}
			}
		})
	}
}

func TestConformanceIngestionIndependentOfPublicGate(t *testing.T) {
	base := startConformanceApp(t, false, false)
	body := []byte(`{"suite":"nimbus-conformance","version":"v1","generated_at":"2026-12-23T12:00:00Z","services":[]}`)
	response, err := http.Post(base+"/api/v1/conformance/scores", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("ingestion with public flag disabled status=%d body=%s", response.StatusCode, raw)
	}
	if strings.Contains(strings.ToLower(string(raw)), "workspace") {
		t.Fatalf("ingestion leaked workspace data: %s", raw)
	}
}

func TestConformanceIngestionAuthErrorsUseStructuredEnvelope(t *testing.T) {
	base := startConformanceApp(t, false, true)
	response, err := http.Post(base+"/api/v1/conformance/scores", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusUnauthorized || !strings.Contains(string(raw), `"error":{"code":"unauthorized"`) {
		t.Fatalf("anonymous ingestion status=%d body=%s", response.StatusCode, raw)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	login, err := client.Post(base+"/api/v1/auth/login", "application/json", strings.NewReader(`{"username":"admin","password":"conformance-test-admin-password"}`))
	if err != nil {
		t.Fatal(err)
	}
	login.Body.Close()
	if login.StatusCode != http.StatusOK {
		t.Fatalf("admin login status=%d", login.StatusCode)
	}
	request, _ := http.NewRequest(http.MethodPost, base+"/api/v1/conformance/scores", strings.NewReader(`{"suite":"nimbus-conformance","version":"v1","generated_at":"2026-12-23T12:00:00Z","services":[]}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Nimbus-Workspace", "default")
	ingested, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer ingested.Body.Close()
	raw, _ = io.ReadAll(ingested.Body)
	if ingested.StatusCode != http.StatusCreated {
		t.Fatalf("authenticated admin ingestion status=%d body=%s", ingested.StatusCode, raw)
	}
}
