// Package otlpreceiver implements the inbound half of Nimbus's OpenTelemetry
// capability: an OTLP/HTTP (JSON) traces receiver so local SDKs, CLIs, and
// queued runners can push spans INTO the emulator where the dashboard's
// Observability view can browse them — entirely on-machine, no collector
// process, no egress required, consistent with Nimbus's
// "emulate everything locally" posture.
//
// It accepts the OTLP/HTTP JSON wire representation of
// ExportTraceServiceRequest (protojson name mapping:
// resourceSpans[].scopeSpans[].spans[]), normalizes received spans, keeps
// them in a bounded in-memory ring, and answers read snapshots. Nimbus never
// forwards inbound spans anywhere; they stay in the local ring.
package otlpreceiver

import (
	"encoding/json"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Span is the receiver's normalized, browsable form of an inbound OTLP span.
type Span struct {
	TraceID  string            `json:"traceId"`
	SpanID   string            `json:"spanId"`
	ParentID string            `json:"parentSpanId,omitempty"`
	Name     string            `json:"name"`
	Kind     int               `json:"kind"`
	Service  string            `json:"service"`
	StartNS  uint64            `json:"startTimeUnixNano"`
	EndNS    uint64            `json:"endTimeUnixNano"`
	Status   string            `json:"status,omitempty"`
	Attrs    map[string]string `json:"attributes,omitempty"`
	Received time.Time         `json:"received"`
}

// Store is a bounded, concurrency-safe ring of normalized spans. Bounded by
// design: the dashboard view is a rolling recent-window, not a durable sink.
type Store struct {
	mu    sync.RWMutex
	cap   int
	spans []Span
	next  int
}

func NewStore(capacity int) *Store {
	if capacity <= 0 {
		capacity = 2048
	}
	return &Store{cap: capacity, spans: make([]Span, capacity)}
}

// Add appends spans to the ring, evicting oldest entries past capacity. Spans
// whose service is Nimbus itself are never stored (avoids self-ingesting the
// dashboard's own trace output into the same view).
func (s *Store) Add(ss ...Span) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sp := range ss {
		if sp.Service == "nimbus" {
			continue
		}
		s.spans[s.next] = sp
		s.next = (s.next + 1) % s.cap
	}
}

// Snapshot returns the stored spans, newest first, optionally filtered to one
// trace. A limit <= 0 means the whole (bounded) ring.
func (s *Store) Snapshot(traceID string, limit int) []Span {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Span, 0, s.cap)
	for i := s.next - 1; i > s.next-1-s.cap; i-- {
		idx := ((i % s.cap) + s.cap) % s.cap
		sp := s.spans[idx]
		if sp.TraceID == "" {
			continue
		}
		if traceID != "" && sp.TraceID != traceID {
			continue
		}
		out = append(out, sp)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// Receiver is the OTLP/HTTP JSON endpoint plus its read API.
type Receiver struct {
	store *Store
}

func New(capacity int) *Receiver {
	return &Receiver{store: NewStore(capacity)}
}

// EnabledFromEnv mirrors observability.EnabledFromEnv's opt-out posture
// (on by default, disabled with NIMBUS_OTEL_RECEIVER=0|false|off|no). A
// distinct variable from the metrics/tracing gate so a deployment can, say,
// export spans to a collector while keeping the local receiver off.
func EnabledFromEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("NIMBUS_OTEL_RECEIVER"))) {
	case "0", "false", "off", "no":
		return false
	default:
		return true
	}
}

func (r *Receiver) Store() *Store { return r.store }

// Handler returns the subtree used by the widget and isolated tests:
//
//	POST /traces  -> OTLP/HTTP JSON ExportTraceServiceRequest ingest (202)
//	GET  /spans   -> JSON snapshot of stored spans (200)
func (r *Receiver) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/traces", r.ingest)
	mux.HandleFunc("/spans", r.snapshot)
	return mux
}

// RegisterRoutes mounts the receiver onto the app's shared extensions mux
// (which carries auth/workspace middleware), mirroring how sibling API
// packages register their /api/v1/* patterns.
func RegisterRoutes(mux *http.ServeMux, rec *Receiver) {
	mux.HandleFunc("POST /api/v1/otel/traces", rec.ingest)
	mux.HandleFunc("GET /api/v1/otel/spans", rec.snapshot)
}

func (r *Receiver) snapshot(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	out := r.store.Snapshot(req.URL.Query().Get("trace_id"), 500)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Received.After(out[j].Received) })
	_ = json.NewEncoder(w).Encode(map[string]any{"spans": out})
}

func (r *Receiver) ingest(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var reqData exportTraceServiceRequest
	if err := json.NewDecoder(req.Body).Decode(&reqData); err != nil {
		http.Error(w, "invalid OTLP/HTTP JSON export request", http.StatusBadRequest)
		return
	}
	var spans []Span
	for _, rs := range reqData.ResourceSpans {
		service := "unknown"
		for _, attr := range rs.Resource.Attributes {
			if attr.Key == "service.name" {
				service = strings.TrimSpace(attr.Value.StringValue)
			}
		}
		for _, ss := range rs.ScopeSpans {
			for _, sp := range ss.Spans {
				spans = append(spans, normalizeSpan(sp, service))
			}
		}
	}
	r.store.Add(spans...)
	w.WriteHeader(http.StatusAccepted)
}

type exportTraceServiceRequest struct {
	ResourceSpans []resourceSpans `json:"resourceSpans"`
}

type resourceSpans struct {
	Resource   resource    `json:"resource"`
	ScopeSpans []scopeSpan `json:"scopeSpans"`
}

type resource struct {
	Attributes []kv `json:"attributes"`
}

type scopeSpan struct {
	Spans []otelSpan `json:"spans"`
}

// Per OTLP/HTTP protojson, timestamp fields are hex-free decimal strings
// (e.g. "1544712660000000000"); SpanID/TraceID are hex strings. Parsed into
// concrete uint64s in normalizeSpan.
type otelSpan struct {
	TraceID           string  `json:"traceId"`
	SpanID            string  `json:"spanId"`
	ParentSpanID      string  `json:"parentSpanId"`
	Name              string  `json:"name"`
	Kind              int     `json:"kind"`
	StartTimeUnixNano string  `json:"startTimeUnixNano"`
	EndTimeUnixNano   string  `json:"endTimeUnixNano"`
	Status            *status `json:"status"`
	Attributes        []kv    `json:"attributes"`
}

type status struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type kv struct {
	Key   string   `json:"key"`
	Value anyValue `json:"value"`
}

type anyValue struct {
	StringValue string `json:"stringValue"`
	BoolValue   bool   `json:"boolValue"`
	IntValue    string `json:"intValue"`
}

// parseNano converts a protojson decimal-strings-second timestamp
// ("startTimeUnixNano": "1544712660000000000") to uint64; 0 on empty/garbage.
func parseNano(s string) uint64 {
	n, _ := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	return n
}

func normalizeSpan(sp otelSpan, service string) Span {
	out := Span{
		TraceID:  sp.TraceID,
		SpanID:   sp.SpanID,
		ParentID: sp.ParentSpanID,
		Name:     sp.Name,
		Kind:     sp.Kind,
		Service:  service,
		StartNS:  parseNano(sp.StartTimeUnixNano),
		EndNS:    parseNano(sp.EndTimeUnixNano),
		Received: time.Now().UTC(),
		Attrs:    map[string]string{},
	}
	if sp.Status != nil {
		out.Status = sp.Status.Message
	}
	for _, a := range sp.Attributes {
		v := a.Value.StringValue
		if v == "" && a.Value.BoolValue {
			v = "true"
		}
		if v == "" {
			v = a.Value.IntValue
		}
		if v != "" {
			out.Attrs[a.Key] = v
		}
	}
	return out
}
