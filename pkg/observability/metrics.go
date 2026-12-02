// Package observability provides Nimbus's dependency-light operational
// telemetry: Prometheus text metrics, HTTP/provider latency accounting,
// readiness helpers, and optional OpenTelemetry export.
package observability

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/felixge/httpsnoop"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

var durationBuckets = [...]float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

type metricKey struct {
	Scope, Provider, Service, Method, Status string
}

type timing struct {
	Count   uint64
	Sum     float64
	Buckets [len(durationBuckets)]uint64
}

// Registry is a process-local metrics accumulator. Durable request/resource
// state remains in the shared database; Prometheus combines per-replica
// counters in the normal way.
type Registry struct {
	started time.Time
	active  atomic.Int64

	mu       sync.RWMutex
	server   map[metricKey]*timing
	provider map[metricKey]*timing
}

func New() *Registry {
	return &Registry{
		started:  time.Now(),
		server:   map[metricKey]*timing{},
		provider: map[metricKey]*timing{},
	}
}

// EnabledFromEnv makes /metrics available unless explicitly disabled.
func EnabledFromEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("NIMBUS_METRICS"))) {
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

// ObserveProvider implements gateway.ProviderObserver.
func (r *Registry) ObserveProvider(provider, service, method string, status int, latency time.Duration) {
	r.observe(r.provider, metricKey{
		Scope: "provider", Provider: provider, Service: service,
		Method: method, Status: strconv.Itoa(status),
	}, latency)
}

func (r *Registry) observe(target map[metricKey]*timing, key metricKey, latency time.Duration) {
	seconds := latency.Seconds()
	r.mu.Lock()
	sample := target[key]
	if sample == nil {
		sample = &timing{}
		target[key] = sample
	}
	sample.Count++
	sample.Sum += seconds
	for i, boundary := range durationBuckets {
		if seconds <= boundary {
			sample.Buckets[i]++
		}
	}
	r.mu.Unlock()
}

// Middleware records bounded-cardinality HTTP server metrics while httpsnoop
// preserves optional interfaces required by h2c, streaming, and WebSockets.
func (r *Registry) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.active.Add(1)
		defer r.active.Add(-1)
		metrics := httpsnoop.CaptureMetrics(next, w, req)
		r.observe(r.server, metricKey{
			Scope: classify(req.URL.Path), Method: req.Method,
			Status: strconv.Itoa(metrics.Code),
		}, metrics.Duration)
	})
}

func classify(path string) string {
	switch {
	case path == "/metrics":
		return "metrics"
	case path == "/api/v1/health":
		return "health"
	case path == "/api/v1/ready":
		return "ready"
	case strings.HasPrefix(path, "/api/v1/"):
		return "admin"
	case strings.HasPrefix(path, "/aws/") || strings.HasPrefix(path, "/azure/") || strings.HasPrefix(path, "/gcp/"):
		return "provider"
	case strings.HasPrefix(path, "/dashboard") || strings.HasPrefix(path, "/assets/"):
		return "dashboard"
	case strings.HasPrefix(path, "/docs") || path == "/swagger" || path == "/openapi.yaml":
		return "docs"
	default:
		return "other"
	}
}

// Handler exposes Prometheus's text exposition format without adding a
// Prometheus client dependency. Resource gauges are read from the shared DB,
// so any replica reports the cluster-wide durable totals.
func (r *Registry) Handler(store *db.Store, version string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintln(w, "# HELP nimbus_build_info Nimbus build information.")
		fmt.Fprintln(w, "# TYPE nimbus_build_info gauge")
		fmt.Fprintf(w, "nimbus_build_info{version=%s} 1\n", quote(version))
		fmt.Fprintln(w, "# HELP nimbus_uptime_seconds Process uptime in seconds.")
		fmt.Fprintln(w, "# TYPE nimbus_uptime_seconds gauge")
		fmt.Fprintf(w, "nimbus_uptime_seconds %.6f\n", time.Since(r.started).Seconds())
		fmt.Fprintln(w, "# HELP nimbus_http_requests_in_flight Current HTTP requests in flight.")
		fmt.Fprintln(w, "# TYPE nimbus_http_requests_in_flight gauge")
		fmt.Fprintf(w, "nimbus_http_requests_in_flight %d\n", r.active.Load())

		r.mu.RLock()
		server := cloneTimings(r.server)
		provider := cloneTimings(r.provider)
		r.mu.RUnlock()
		writeTimings(w, "nimbus_http_server", server, false)
		writeTimings(w, "nimbus_provider", provider, true)

		dbUp := 0
		if store != nil && store.DB().PingContext(req.Context()) == nil {
			dbUp = 1
		}
		fmt.Fprintln(w, "# HELP nimbus_db_up Whether the state database is reachable.")
		fmt.Fprintln(w, "# TYPE nimbus_db_up gauge")
		fmt.Fprintf(w, "nimbus_db_up %d\n", dbUp)
		writeResourceGauges(req.Context(), w, store)
	})
}

func cloneTimings(input map[metricKey]*timing) map[metricKey]timing {
	out := make(map[metricKey]timing, len(input))
	for key, value := range input {
		out[key] = *value
	}
	return out
}

func writeTimings(w http.ResponseWriter, prefix string, samples map[metricKey]timing, withProvider bool) {
	keys := make([]metricKey, 0, len(samples))
	for key := range samples {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i]) < fmt.Sprint(keys[j]) })
	fmt.Fprintf(w, "# HELP %s_requests_total Completed HTTP requests.\n", prefix)
	fmt.Fprintf(w, "# TYPE %s_requests_total counter\n", prefix)
	fmt.Fprintf(w, "# HELP %s_request_duration_seconds Completed HTTP request latency.\n", prefix)
	fmt.Fprintf(w, "# TYPE %s_request_duration_seconds histogram\n", prefix)
	for _, key := range keys {
		sample := samples[key]
		labels := baseLabels(key, withProvider)
		fmt.Fprintf(w, "%s_requests_total{%s} %d\n", prefix, labels, sample.Count)
		for i, boundary := range durationBuckets {
			fmt.Fprintf(w, "%s_request_duration_seconds_bucket{%s,le=%s} %d\n",
				prefix, labels, quote(strconv.FormatFloat(boundary, 'g', -1, 64)), sample.Buckets[i])
		}
		fmt.Fprintf(w, "%s_request_duration_seconds_bucket{%s,le=\"+Inf\"} %d\n", prefix, labels, sample.Count)
		fmt.Fprintf(w, "%s_request_duration_seconds_sum{%s} %.9f\n", prefix, labels, sample.Sum)
		fmt.Fprintf(w, "%s_request_duration_seconds_count{%s} %d\n", prefix, labels, sample.Count)
	}
}

func baseLabels(key metricKey, withProvider bool) string {
	labels := []string{"method=" + quote(key.Method), "status=" + quote(key.Status)}
	if withProvider {
		labels = append(labels, "provider="+quote(key.Provider), "service="+quote(key.Service))
	} else {
		labels = append(labels, "scope="+quote(key.Scope))
	}
	return strings.Join(labels, ",")
}

func quote(value string) string {
	return strconv.Quote(strings.ReplaceAll(value, "\n", ""))
}

func writeResourceGauges(ctx context.Context, w http.ResponseWriter, store *db.Store) {
	fmt.Fprintln(w, "# HELP nimbus_resources Durable resources across all workspaces.")
	fmt.Fprintln(w, "# TYPE nimbus_resources gauge")
	if store == nil {
		return
	}
	rows, err := store.DB().QueryContext(ctx, `SELECT provider,service,COUNT(*) FROM resources GROUP BY provider,service ORDER BY provider,service`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var provider, service string
		var count int
		if rows.Scan(&provider, &service, &count) == nil {
			fmt.Fprintf(w, "nimbus_resources{provider=%s,service=%s} %d\n", quote(provider), quote(service), count)
		}
	}
}
