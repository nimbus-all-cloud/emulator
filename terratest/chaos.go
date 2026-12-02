package nimbustest

// Chaos/fault-injection and deterministic-clock helpers (SPEC-PHASE2 §3).
// They drive the /api/v1/chaos endpoints of the running instance.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"
)

// ChaosRule mirrors the chaos API rule shape. Empty matcher fields are
// wildcards; an empty Namespace is the global rule namespace applying to
// all requests.
type ChaosRule struct {
	Namespace   string  `json:"namespace,omitempty"`
	Provider    string  `json:"provider,omitempty"`
	Service     string  `json:"service,omitempty"`
	PathPattern string  `json:"path_pattern,omitempty"`
	LatencyMS   int     `json:"latency_ms,omitempty"`
	ErrorRate   float64 `json:"error_rate,omitempty"`
	ErrorStatus int     `json:"error_status,omitempty"`
	ErrorBody   string  `json:"error_body,omitempty"`
}

// WithChaos installs chaos rules on the instance right after boot (before
// the test body runs). The test fails if any rule cannot be created.
func WithChaos(rules ...ChaosRule) Option {
	return func(c *config) {
		c.postBoot = append(c.postBoot, func(t testing.TB, i *Instance) {
			for _, r := range rules {
				i.AddChaosRule(t, r)
			}
		})
	}
}

// AddChaosRule posts one rule to /api/v1/chaos/rules and fails the test on
// error. It returns the created rule id.
func (i *Instance) AddChaosRule(t testing.TB, rule ChaosRule) int64 {
	t.Helper()
	body, err := json.Marshal(rule)
	if err != nil {
		t.Fatalf("nimbustest: marshal chaos rule: %v", err)
	}
	resp, err := i.client.Post(i.Endpoint()+"/api/v1/chaos/rules",
		"application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("nimbustest: post chaos rule: %v", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("nimbustest: chaos rule rejected: status %s: %s", resp.Status, out)
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(out, &created); err != nil {
		t.Fatalf("nimbustest: decode chaos rule: %v", err)
	}
	return created.ID
}

// clockStatus mirrors GET /api/v1/chaos/clock.
type clockStatus struct {
	Frozen bool    `json:"frozen"`
	Time   string  `json:"time"`
	Rate   float64 `json:"rate"`
}

// getClock reads the instance clock state.
func (i *Instance) getClock(t testing.TB) clockStatus {
	t.Helper()
	resp, err := i.client.Get(i.Endpoint() + "/api/v1/chaos/clock")
	if err != nil {
		t.Fatalf("nimbustest: get clock: %v", err)
	}
	defer resp.Body.Close()
	var st clockStatus
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		t.Fatalf("nimbustest: decode clock: %v", err)
	}
	return st
}

func (i *Instance) setClock(t testing.TB, payload map[string]any) clockStatus {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("nimbustest: marshal clock: %v", err)
	}
	resp, err := i.client.Post(i.Endpoint()+"/api/v1/chaos/clock",
		"application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("nimbustest: set clock: %v", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("nimbustest: set clock rejected: status %s: %s", resp.Status, out)
	}
	var st clockStatus
	if err := json.Unmarshal(out, &st); err != nil {
		t.Fatalf("nimbustest: decode clock: %v", err)
	}
	return st
}

// FreezeClock freezes the deterministic clock at `at`: every db timestamp
// (created_at of resources created through the API, etc.) equals `at` until
// AdvanceClock/ResetClock. The clock is reset to real time automatically in
// t.Cleanup. Each nimbustest Instance has its own store and workspace clock,
// so independently created instances remain parallel-safe.
func (i *Instance) FreezeClock(t testing.TB, at time.Time) {
	t.Helper()
	i.setClock(t, map[string]any{
		"frozen": true,
		"time":   at.UTC().Format(time.RFC3339Nano),
	})
	t.Cleanup(func() { i.resetClockSilently() })
}

// AdvanceClock moves the frozen clock forward by d (keeping it frozen at
// the new value). Fails the test if the clock is not frozen.
func (i *Instance) AdvanceClock(t testing.TB, d time.Duration) {
	t.Helper()
	st := i.getClock(t)
	if !st.Frozen {
		t.Fatalf("nimbustest: AdvanceClock requires a frozen clock (call FreezeClock first)")
	}
	cur, err := time.Parse(time.RFC3339Nano, st.Time)
	if err != nil {
		t.Fatalf("nimbustest: parse clock time %q: %v", st.Time, err)
	}
	i.setClock(t, map[string]any{
		"frozen": true,
		"time":   cur.Add(d).UTC().Format(time.RFC3339Nano),
	})
	t.Cleanup(func() { i.resetClockSilently() })
}

// ResetClock returns the instance to real time immediately.
func (i *Instance) ResetClock(t testing.TB) {
	t.Helper()
	req, err := http.NewRequest(http.MethodDelete, i.Endpoint()+"/api/v1/chaos/clock", nil)
	if err != nil {
		t.Fatalf("nimbustest: reset clock: %v", err)
	}
	resp, err := i.client.Do(req)
	if err != nil {
		t.Fatalf("nimbustest: reset clock: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("nimbustest: reset clock: status %s", resp.Status)
	}
}

// resetClockSilently best-effort resets the clock from cleanup hooks (the
// owning test may already have failed; never mask that with a new failure).
func (i *Instance) resetClockSilently() {
	req, err := http.NewRequest(http.MethodDelete, i.Endpoint()+"/api/v1/chaos/clock", nil)
	if err != nil {
		return
	}
	resp, err := i.client.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}

// String formats the rule for test logs.
func (r ChaosRule) String() string {
	return fmt.Sprintf("ChaosRule{ns:%q %s/%s %q latency:%dms err:%.2f/%d}",
		r.Namespace, r.Provider, r.Service, r.PathPattern, r.LatencyMS,
		r.ErrorRate, r.ErrorStatus)
}
