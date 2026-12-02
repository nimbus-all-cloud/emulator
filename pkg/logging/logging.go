// Package logging owns Nimbus's process-wide runtime logging contract.
// Configuration is evaluated once at startup so every component receives the
// same immutable minimum level.
package logging

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/felixge/httpsnoop"
)

const (
	// LevelEnv selects the minimum emitted runtime log level.
	LevelEnv = "NIMBUS_LOG_LEVEL"
	// DefaultLevelName is used when LevelEnv is unset or empty.
	DefaultLevelName = "INFO"
)

// ParseLevel resolves a case-insensitive user value. WARNING is accepted as
// a convenience alias, while the canonical emitted/configured name is WARN.
func ParseLevel(raw string) (slog.Level, error) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "", "INFO":
		return slog.LevelInfo, nil
	case "DEBUG":
		return slog.LevelDebug, nil
	case "WARN", "WARNING":
		return slog.LevelWarn, nil
	case "ERROR":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("%s must be DEBUG, INFO, WARN, or ERROR; got %q", LevelEnv, raw)
	}
}

// LevelFromEnv returns the immutable minimum level selected for this process.
func LevelFromEnv() (slog.Level, error) {
	return ParseLevel(os.Getenv(LevelEnv))
}

// New builds Nimbus's structured text logger at the selected minimum level.
func New(output io.Writer, level slog.Level) *slog.Logger {
	return slog.New(slog.NewTextHandler(output, &slog.HandlerOptions{Level: level}))
}

// NewFromEnv builds a logger and returns its resolved minimum level.
func NewFromEnv(output io.Writer) (*slog.Logger, slog.Level, error) {
	level, err := LevelFromEnv()
	if err != nil {
		return nil, slog.LevelInfo, err
	}
	return New(output, level), level, nil
}

// Allows reports whether a configured minimum level emits an event level.
func Allows(configured, event slog.Level) bool {
	return event >= configured
}

// HTTPMiddleware establishes one request ID for every route, emits safe
// successful request summaries at DEBUG, client failures at WARN, and server
// failures at ERROR. It deliberately excludes query strings, credential or
// arbitrary headers, and bodies; only the request-correlation ID is retained.
func HTTPMiddleware(logger *slog.Logger, next http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := strings.TrimSpace(r.Header.Get("X-Nimbus-Request-ID"))
		if requestID == "" || len(requestID) > 128 {
			requestID = newRequestID()
			r.Header.Set("X-Nimbus-Request-ID", requestID)
		}
		w.Header().Set("X-Nimbus-Request-ID", requestID)

		metrics := httpsnoop.CaptureMetrics(next, w, r)
		level := slog.LevelDebug
		message := "http request completed"
		switch {
		case metrics.Code >= http.StatusInternalServerError:
			level = slog.LevelError
			message = "http request failed"
		case metrics.Code >= http.StatusBadRequest:
			level = slog.LevelWarn
			message = "http request rejected"
		}
		logger.LogAttrs(r.Context(), level, message,
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.String("scope", requestScope(r.URL.Path)),
			slog.Int("status", metrics.Code),
			slog.Int64("duration_ms", metrics.Duration.Milliseconds()),
			slog.Int64("bytes", metrics.Written),
			slog.String("request_id", requestID),
		)
	})
}

func newRequestID() string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("req-%d", time.Now().UnixNano())
	}
	return "req_" + hex.EncodeToString(raw[:])
}

func requestScope(path string) string {
	switch {
	case path == "/api/v1/health":
		return "health"
	case path == "/api/v1/ready":
		return "ready"
	case path == "/metrics":
		return "metrics"
	case strings.HasPrefix(path, "/api/v1/"):
		return "admin"
	case strings.HasPrefix(path, "/aws/") || strings.HasPrefix(path, "/azure/") || strings.HasPrefix(path, "/gcp/"):
		return "provider"
	case strings.HasPrefix(path, "/dashboard") || strings.HasPrefix(path, "/assets/") || path == "/login":
		return "dashboard"
	case strings.HasPrefix(path, "/docs") || path == "/swagger" || path == "/openapi.yaml":
		return "docs"
	default:
		return "other"
	}
}

// Enabled is a small helper for callers that need to gate non-slog startup
// presentation, such as the human-readable banner.
func Enabled(logger *slog.Logger, level slog.Level) bool {
	return logger != nil && logger.Enabled(context.Background(), level)
}
