package producttelemetry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDisabledByDefaultAndStrictConfiguration(t *testing.T) {
	for _, name := range []string{EnvEnabled, EnvEndpoint, EnvInterval, EnvToken} {
		t.Setenv(name, "")
	}
	manager, err := NewFromEnv(nil, "test")
	if err != nil || manager.Enabled() {
		t.Fatalf("default manager enabled=%v err=%v", manager.Enabled(), err)
	}
	if err := manager.Flush(context.Background()); err == nil {
		t.Fatal("disabled manager must not send")
	}

	t.Setenv(EnvEnabled, "sometimes")
	if _, err := NewFromEnv(nil, "test"); err == nil {
		t.Fatal("ambiguous opt-in value must fail")
	}
	t.Setenv(EnvEnabled, "1")
	t.Setenv(EnvEndpoint, "")
	if _, err := NewFromEnv(nil, "test"); err == nil {
		t.Fatal("enabled telemetry without explicit endpoint must fail")
	}
	if _, err := New(Config{Enabled: true, Endpoint: "http://example.com/collect"}, nil, "test"); err == nil {
		t.Fatal("non-loopback cleartext endpoint must fail")
	}
}

func TestAnonymizedPayloadAndCounterReset(t *testing.T) {
	received := make(chan []byte, 1)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		received <- body
		w.WriteHeader(http.StatusNoContent)
	}))
	defer collector.Close()
	manager, err := New(Config{Enabled: true, Endpoint: collector.URL, Interval: time.Hour}, nil, "1.0.1")
	if err != nil {
		t.Fatal(err)
	}
	manager.ObserveProvider("aws", "secret-service-name", "PUT", 200, time.Millisecond)
	manager.ObserveProvider("private-plugin", "secret", "POST", 500, time.Millisecond)
	handler := manager.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/v1/marketplace/validations?workspace=secret", nil))
	if err := manager.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	raw := <-received
	var payload Payload
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ProviderRequests["aws"] != 1 || payload.ProviderRequests["custom"] != 1 || payload.FeatureUses["marketplace"] != 1 {
		t.Fatalf("unexpected aggregate payload: %#v", payload)
	}
	for _, forbidden := range []string{"secret-service-name", "private-plugin", "workspace", "resource_name", "user", "hostname", "ip_address"} {
		if strings.Contains(strings.ToLower(string(raw)), strings.ToLower(forbidden)) {
			t.Fatalf("payload contains forbidden value/key %q: %s", forbidden, raw)
		}
	}
	preview := manager.Status().CurrentPreview
	if len(preview.ProviderRequests) != 0 || len(preview.FeatureUses) != 0 {
		t.Fatalf("successfully delivered counters were not reset: %#v", preview)
	}
}

func TestStatusEndpointShowsExactPreviewWithoutTokenOrPath(t *testing.T) {
	manager, err := New(Config{Enabled: true, Endpoint: "https://telemetry.example.test/v1/collect?source=nimbus", Token: "top-secret"}, nil, "test")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	RegisterRoutes(mux, manager)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/telemetry", nil))
	if recorder.Code != 200 {
		t.Fatalf("status = %d", recorder.Code)
	}
	body := recorder.Body.String()
	if strings.Contains(body, "top-secret") || strings.Contains(body, "/v1/collect") || strings.Contains(body, "source=nimbus") {
		t.Fatalf("status leaked endpoint detail or token: %s", body)
	}
	if !strings.Contains(body, `"destination":"https://telemetry.example.test"`) || !strings.Contains(body, `"enabled":true`) {
		t.Fatalf("status omitted safe configuration: %s", body)
	}
}
