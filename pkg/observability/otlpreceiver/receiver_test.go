package otlpreceiver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const sampleOTLP = `{
  "resourceSpans": [
    {
      "resource": {
        "attributes": [
          {"key": "service.name", "value": {"stringValue": "app-service"}}
        ]
      },
      "scopeSpans": [
        {
          "spans": [
            {
              "traceId": "0af7651916cd43dd8448eb211c80319c",
              "spanId": "b7ad6b7169203331",
              "parentSpanId": "9fc1f8c27e3a9e1d",
              "name": "POST /orders",
              "kind": 2,
              "startTimeUnixNano": "1544712660000000000",
              "endTimeUnixNano": "1544712661000000000",
              "attributes": [
                {"key": "http.method", "value": {"stringValue": "POST"}},
                {"key": "attempts", "value": {"intValue": "3"}}
              ],
              "status": {"code": 2, "message": "OK"}
            }
          ]
        }
      ]
    }
  ]
}`

func TestIngestAndSnapshot(t *testing.T) {
	rec := New(16)
	h := rec.Handler()

	req := httptest.NewRequest(http.MethodPost, "/traces", bytes.NewBufferString(sampleOTLP))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("ingest status = %d, want %d", w.Code, http.StatusAccepted)
	}

	req = httptest.NewRequest(http.MethodGet, "/spans", nil)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("snapshot status = %d, want %d", w.Code, http.StatusOK)
	}
	var body struct {
		Spans []Span `json:"spans"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if len(body.Spans) != 1 {
		t.Fatalf("stored spans = %d, want 1 (got %s)", len(body.Spans), w.Body.String())
	}
	sp := body.Spans[0]
	if sp.TraceID != "0af7651916cd43dd8448eb211c80319c" || sp.SpanID != "b7ad6b7169203331" {
		t.Fatalf("ids not preserved: %+v", sp)
	}
	if sp.Name != "POST /orders" || sp.Service != "app-service" {
		t.Fatalf("span name/service wrong: %+v", sp)
	}
	if sp.Attrs["http.method"] != "POST" || sp.Attrs["attempts"] != "3" {
		t.Fatalf("attributes not flattened: %+v", sp.Attrs)
	}
	if sp.Status != "OK" {
		t.Fatalf("status message not carried: %q", sp.Status)
	}
	if !sp.Received.IsZero() {
		t.Logf("received timestamp present: %s", sp.Received)
	}
}

func TestIngestRejectsBadJSON(t *testing.T) {
	rec := New(4)
	h := rec.Handler()
	req := httptest.NewRequest(http.MethodPost, "/traces", strings.NewReader("{not json"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad payload status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestStoreIsBounded(t *testing.T) {
	s := NewStore(4)
	for i := 0; i < 10; i++ {
		s.Add(Span{TraceID: "tid", SpanID: "sid", Name: "x", Service: "svc"})
	}
	if got := len(s.Snapshot("", 0)); got > 4 {
		t.Fatalf("ring exceeded capacity: %d stored", got)
	}
}

func TestSelfIngestNeverStored(t *testing.T) {
	s := NewStore(4)
	s.Add(Span{Service: "nimbus", TraceID: "x"})
	s.Add(Span{Service: "user-app", TraceID: "y"})
	if got := len(s.Snapshot("", 0)); got != 1 {
		t.Fatalf("self-ingest counted in view: stored=%d, want 1", got)
	}
}
