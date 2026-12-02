package logging

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseLevel(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		input string
		want  slog.Level
	}{
		{"", slog.LevelInfo},
		{" debug ", slog.LevelDebug},
		{"INFO", slog.LevelInfo},
		{"warn", slog.LevelWarn},
		{"WARNING", slog.LevelWarn},
		{"Error", slog.LevelError},
	} {
		test := test
		t.Run(test.input, func(t *testing.T) {
			t.Parallel()
			got, err := ParseLevel(test.input)
			if err != nil || got != test.want {
				t.Fatalf("ParseLevel(%q) = %v, %v; want %v", test.input, got, err, test.want)
			}
		})
	}
	if _, err := ParseLevel("TRACE"); err == nil || !strings.Contains(err.Error(), LevelEnv) {
		t.Fatalf("ParseLevel(TRACE) error = %v, want actionable configuration error", err)
	}
}

func TestLoggerFiltersAtConfiguredLevel(t *testing.T) {
	var output bytes.Buffer
	logger := New(&output, slog.LevelError)
	logger.Debug("hidden debug")
	logger.Info("hidden info")
	logger.Warn("hidden warning")
	logger.Error("visible error", "code", 500)

	logs := output.String()
	if strings.Contains(logs, "hidden") {
		t.Fatalf("ERROR logger emitted lower-level records: %s", logs)
	}
	if !strings.Contains(logs, "level=ERROR") || !strings.Contains(logs, "visible error") || !strings.Contains(logs, "code=500") {
		t.Fatalf("ERROR logger output = %q", logs)
	}
}

func TestHTTPMiddlewareDebugSummaryExcludesSensitiveRequestData(t *testing.T) {
	var output bytes.Buffer
	logger := New(&output, slog.LevelDebug)
	handler := HTTPMiddleware(logger, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("created"))
	}))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/resources?token=do-not-log", strings.NewReader(`{"password":"do-not-log"}`))
	req.Header.Set("Authorization", "Bearer do-not-log")
	req.Header.Set("X-Nimbus-Request-ID", "req_test")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)

	logs := output.String()
	for _, want := range []string{"level=DEBUG", "method=POST", "path=/api/v1/resources", "scope=admin", "status=201", "request_id=req_test"} {
		if !strings.Contains(logs, want) {
			t.Errorf("debug request log missing %q: %s", want, logs)
		}
	}
	if strings.Contains(logs, "do-not-log") {
		t.Fatalf("debug request log disclosed query/header/body value: %s", logs)
	}
}

func TestHTTPMiddlewareAssignsRequestIDAndLogsClientFailureAtWarn(t *testing.T) {
	var output bytes.Buffer
	logger := New(&output, slog.LevelInfo)
	handler := HTTPMiddleware(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Nimbus-Request-ID"); !strings.HasPrefix(got, "req_") {
			t.Errorf("handler request ID = %q", got)
		}
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/aws/clusters?secret=hidden", nil))

	requestID := res.Header().Get("X-Nimbus-Request-ID")
	if !strings.HasPrefix(requestID, "req_") {
		t.Fatalf("response request ID = %q", requestID)
	}
	logs := output.String()
	for _, want := range []string{"level=WARN", `msg="http request rejected"`, "path=/aws/clusters", "scope=provider", "status=401", "request_id=" + requestID} {
		if !strings.Contains(logs, want) {
			t.Errorf("client failure log missing %q: %s", want, logs)
		}
	}
	if strings.Contains(logs, "secret=hidden") || strings.Contains(logs, "unauthorized") {
		t.Fatalf("client failure log disclosed query or response body: %s", logs)
	}
}

func TestHTTPMiddlewareLogsServerFailureAtError(t *testing.T) {
	var output bytes.Buffer
	logger := New(&output, slog.LevelError)
	handler := HTTPMiddleware(logger, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "internal", http.StatusServiceUnavailable)
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/ready", nil))

	logs := output.String()
	if !strings.Contains(logs, "level=ERROR") || !strings.Contains(logs, "status=503") || !strings.Contains(logs, "scope=ready") {
		t.Fatalf("server failure log = %q", logs)
	}
}
