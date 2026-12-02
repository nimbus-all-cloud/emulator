package observability

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMetricsMiddlewareAndProviderObserver(t *testing.T) {
	registry := New()
	handler := registry.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/v1/workspaces", nil))
	registry.ObserveProvider("aws", "s3", http.MethodPut, http.StatusOK, 3*time.Millisecond)

	recorder := httptest.NewRecorder()
	registry.Handler(nil, "0.6.0-test").ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := recorder.Body.String()
	for _, want := range []string{
		`nimbus_build_info{version="0.6.0-test"} 1`,
		`nimbus_http_server_requests_total{method="POST",status="201",scope="admin"} 1`,
		`nimbus_provider_requests_total{method="PUT",status="200",provider="aws",service="s3"} 1`,
		`nimbus_db_up 0`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics missing %q:\n%s", want, body)
		}
	}
}

func TestMetricsCanBeDisabled(t *testing.T) {
	t.Setenv("NIMBUS_METRICS", "false")
	if EnabledFromEnv() {
		t.Fatal("metrics unexpectedly enabled")
	}
}

func TestTracingDisabledWithoutEndpoint(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	ctx := context.Background()
	shutdown, enabled, err := ConfigureTracing(ctx, nil, "test")
	if err != nil || enabled {
		t.Fatalf("ConfigureTracing = enabled %v err %v", enabled, err)
	}
	if err := shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}
