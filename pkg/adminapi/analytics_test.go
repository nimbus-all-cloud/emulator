package adminapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

func TestRequestAnalyticsAggregatesWindowAndProvider(t *testing.T) {
	server, store := testServer(t)
	now := time.Now().UTC()
	entries := []db.RequestEntry{
		{Ts: now.Add(-55 * time.Minute).Format(time.RFC3339Nano), Provider: "aws", Service: "s3", Method: "GET", Path: "/aws/a", Status: 200, LatencyMs: 10},
		{Ts: now.Add(-25 * time.Minute).Format(time.RFC3339Nano), Provider: "aws", Service: "s3", Method: "PUT", Path: "/aws/a", Status: 503, LatencyMs: 120},
		{Ts: now.Add(-5 * time.Minute).Format(time.RFC3339Nano), Provider: "gcp", Service: "storage", Method: "GET", Path: "/gcp/b", Status: 200, LatencyMs: 50},
		{Ts: now.Add(-2 * time.Hour).Format(time.RFC3339Nano), Provider: "azure", Service: "blob", Method: "GET", Path: "/azure/c", Status: 200, LatencyMs: 999},
	}
	for _, entry := range entries {
		if err := store.WriteRequest(entry); err != nil {
			t.Fatal(err)
		}
	}

	response := getJSON(t, server.URL+"/api/v1/analytics/requests?window=1h&bucket=15m")
	totals := response["totals"].(map[string]any)
	if totals["requests"] != float64(3) || totals["errors"] != float64(1) {
		t.Fatalf("totals = %#v", totals)
	}
	if totals["average_latency_ms"] != float64(60) || totals["p95_latency_ms"] != float64(120) || totals["max_latency_ms"] != float64(120) {
		t.Fatalf("latency totals = %#v", totals)
	}
	if len(response["services"].([]any)) != 2 || len(response["series"].([]any)) < 4 {
		t.Fatalf("analytics = %#v", response)
	}

	aws := getJSON(t, server.URL+"/api/v1/analytics/requests?window=1h&provider=aws")
	awsTotals := aws["totals"].(map[string]any)
	if awsTotals["requests"] != float64(2) || awsTotals["errors"] != float64(1) {
		t.Fatalf("AWS totals = %#v", awsTotals)
	}
}

func TestRequestAnalyticsRejectsUnsafeRanges(t *testing.T) {
	server, _ := testServer(t)
	for _, query := range []string{"window=5m", "window=721h", "window=1h&bucket=1s", "window=720h&bucket=1m"} {
		response, err := http.Get(server.URL + "/api/v1/analytics/requests?" + query)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusBadRequest {
			t.Fatalf("query %q status = %d, want 400", query, response.StatusCode)
		}
	}
}
