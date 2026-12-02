package nimbustest_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	nimbustest "github.com/nimbus-all-cloud/emulator/terratest"
)

func TestWithChaosLatency(t *testing.T) {
	inst := nimbustest.New(t, nimbustest.WithChaos(nimbustest.ChaosRule{
		Provider: "aws", Service: "s3", LatencyMS: 200,
	}))

	start := time.Now()
	createBucket(t, inst, "tt-chaos-latency")
	elapsed := time.Since(start)
	if elapsed < 200*time.Millisecond {
		t.Fatalf("expected >=200ms injected latency, got %v", elapsed)
	}
}

func TestWithChaosErrorRateApproximately(t *testing.T) {
	inst := nimbustest.New(t, nimbustest.WithChaos(nimbustest.ChaosRule{
		Provider: "aws", Service: "s3", ErrorRate: 0.5,
	}))

	const n = 200
	errs := 0
	for k := 0; k < n; k++ {
		status, _ := doReq(t, http.MethodPut,
			inst.AWSEndpoint()+fmt.Sprintf("tt-chaos-err-%d", k), nil, "")
		if status == http.StatusServiceUnavailable {
			errs++
		} else if status != http.StatusOK {
			t.Fatalf("unexpected status %d", status)
		}
	}
	// p=0.5, n=200 → mean 100, σ≈7.1. [60,140] is >5σ — flaky-safe while
	// still proving the rate is approximately honored.
	if errs < 60 || errs > 140 {
		t.Fatalf("error rate ~0.5 expected over %d calls, got %d errors", n, errs)
	}
	if errs == 0 {
		t.Fatal("expected some injected errors")
	}
}

func TestFreezeClockReflectedInCreatedAt(t *testing.T) {
	inst := nimbustest.New(t)
	frozen := time.Date(2031, 6, 7, 8, 9, 10, 0, time.UTC)
	inst.FreezeClock(t, frozen)

	createBucket(t, inst, "tt-chaos-frozen")

	createdAt := resourceCreatedAt(t, inst, "tt-chaos-frozen")
	ts, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil || !ts.Equal(frozen) {
		t.Fatalf("created_at = %q (err %v), want frozen %v", createdAt, err, frozen)
	}

	// Advance the frozen clock; the next resource carries the new time.
	inst.AdvanceClock(t, 2*time.Hour)
	createBucket(t, inst, "tt-chaos-advanced")
	createdAt = resourceCreatedAt(t, inst, "tt-chaos-advanced")
	ts, err = time.Parse(time.RFC3339Nano, createdAt)
	if want := frozen.Add(2 * time.Hour); err != nil || !ts.Equal(want) {
		t.Fatalf("created_at = %q (err %v), want advanced %v", createdAt, err, want)
	}

	// Reset → real time.
	inst.ResetClock(t)
	createBucket(t, inst, "tt-chaos-realtime")
	createdAt = resourceCreatedAt(t, inst, "tt-chaos-realtime")
	ts, _ = time.Parse(time.RFC3339Nano, createdAt)
	if ts.Before(time.Now().Add(-time.Minute)) {
		t.Fatalf("created_at after reset should be ~now, got %v", ts)
	}
}

// resourceCreatedAt fetches created_at of the named S3 bucket from the
// resource registry.
func resourceCreatedAt(t *testing.T, inst *nimbustest.Instance, name string) string {
	t.Helper()
	status, body := doReq(t, http.MethodGet,
		inst.Endpoint()+"/api/v1/resources?provider=aws&service=s3&q="+name, nil, "")
	if status != http.StatusOK {
		t.Fatalf("list resources: status %d: %s", status, body)
	}
	var out struct {
		Resources []struct {
			Name      string `json:"name"`
			CreatedAt string `json:"created_at"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode resources: %v", err)
	}
	for _, r := range out.Resources {
		if r.Name == name {
			return r.CreatedAt
		}
	}
	t.Fatalf("resource %s not found in registry", name)
	return ""
}
