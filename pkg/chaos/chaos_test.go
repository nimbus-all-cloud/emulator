package chaos_test

// End-to-end tests: chaos rules and the deterministic clock exercised
// through a real booted app (gateway router + S3 emulation + admin API).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/app"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

// boot starts an in-process app on 127.0.0.1:0 with a temp-dir SQLite store
// and returns its base URL.
func boot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	a, err := app.New(app.Options{
		Gateway: gateway.Config{Port: fmt.Sprintf("%d", l.Addr().(*net.TCPAddr).Port), DefaultRegion: "us-east-1"},
		DB:      db.Config{SQLitePath: filepath.Join(dir, "nimbus.db")},
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		l.Close()
		t.Fatalf("app.New: %v", err)
	}
	go func() { _ = a.ListenAndServe(l) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = a.Shutdown(ctx)
		cancel()
	})
	return "http://" + l.Addr().String()
}

func do(t *testing.T, method, url string, body any, headers map[string]string) *http.Response {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	return resp
}

func readJSON(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode response (%s): %v", resp.Status, err)
	}
	return out
}

func createRule(t *testing.T, base string, rule map[string]any) map[string]any {
	t.Helper()
	resp := do(t, http.MethodPost, base+"/api/v1/chaos/rules", rule, nil)
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("create rule: status %s: %s", resp.Status, b)
	}
	return readJSON(t, resp)
}

func putBucket(t *testing.T, base, bucket string, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, base+"/aws/"+bucket, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT bucket %s: %v", bucket, err)
	}
	return resp
}

func TestRuleCRUD(t *testing.T) {
	base := boot(t)

	created := createRule(t, base, map[string]any{
		"provider": "aws", "service": "s3", "latency_ms": 5,
	})
	id := created["id"].(float64)
	if id <= 0 {
		t.Fatalf("created rule must return a generated positive ID: %v", created)
	}
	if created["enabled"] != true {
		t.Fatalf("new rule should be enabled: %v", created)
	}

	// List shows it.
	resp := do(t, http.MethodGet, base+"/api/v1/chaos/rules", nil, nil)
	list := readJSON(t, resp)
	rules := list["rules"].([]any)
	if len(rules) != 1 {
		t.Fatalf("expected 1 rule, got %d", len(rules))
	}

	// PATCH disables it and changes latency.
	resp = do(t, http.MethodPatch,
		fmt.Sprintf("%s/api/v1/chaos/rules/%d", base, int64(id)),
		map[string]any{"enabled": false, "latency_ms": 42}, nil)
	patched := readJSON(t, resp)
	if patched["enabled"] != false || patched["latency_ms"].(float64) != 42 {
		t.Fatalf("patch not applied: %v", patched)
	}

	// DELETE removes it.
	resp = do(t, http.MethodDelete,
		fmt.Sprintf("%s/api/v1/chaos/rules/%d", base, int64(id)), nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: status %s", resp.Status)
	}
	resp = do(t, http.MethodGet, base+"/api/v1/chaos/rules", nil, nil)
	list = readJSON(t, resp)
	if n := len(list["rules"].([]any)); n != 0 {
		t.Fatalf("expected 0 rules after delete, got %d", n)
	}

	// DELETE of a missing rule → 404.
	resp = do(t, http.MethodDelete,
		fmt.Sprintf("%s/api/v1/chaos/rules/%d", base, int64(id)), nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("delete missing: status %s", resp.Status)
	}
}

func TestLatencyInjectionViaS3(t *testing.T) {
	base := boot(t)
	createRule(t, base, map[string]any{
		"provider": "aws", "service": "s3", "latency_ms": 150,
	})

	start := time.Now()
	resp := putBucket(t, base, "chaos-latency-bucket", nil)
	resp.Body.Close()
	elapsed := time.Since(start)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT bucket: status %s", resp.Status)
	}
	if elapsed < 150*time.Millisecond {
		t.Fatalf("expected >=150ms injected latency, got %v", elapsed)
	}
}

func TestErrorInjectionViaS3(t *testing.T) {
	base := boot(t)

	// Deterministic error: rate 1.0, default status 503 + default body.
	createRule(t, base, map[string]any{
		"provider": "aws", "service": "s3", "error_rate": 1.0,
	})
	resp := putBucket(t, base, "chaos-err-bucket", nil)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %s", resp.Status)
	}
	if !bytes.Contains(body, []byte("chaos injected")) {
		t.Fatalf("expected default fault body, got %s", body)
	}

	// 429 faults carry Retry-After: 1.
	createRule(t, base, map[string]any{
		"provider": "aws", "service": "sqs", "error_rate": 1.0,
		"error_status": 429, "error_body": `{"error":"slow down"}`,
	})
	resp = do(t, http.MethodGet, base+"/aws/?Action=ListQueues", nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %s", resp.Status)
	}
	if ra := resp.Header.Get("Retry-After"); ra != "1" {
		t.Fatalf("expected Retry-After: 1, got %q", ra)
	}

	// No matching rule → passthrough (gcp has no rules).
	resp = do(t, http.MethodGet, base+"/gcp/", nil, nil)
	resp.Body.Close()
	if resp.StatusCode == http.StatusServiceUnavailable {
		t.Fatal("unmatched provider must pass through")
	}
}

func TestMatchPrecedenceViaAPI(t *testing.T) {
	base := boot(t)

	// Global rule errors everything; service-specific rule overrides with
	// latency only (no error) — most specific wins, so S3 calls succeed.
	createRule(t, base, map[string]any{"error_rate": 1.0})
	createRule(t, base, map[string]any{
		"provider": "aws", "service": "s3", "error_rate": 0.0,
	})
	resp := putBucket(t, base, "chaos-precedence-bucket", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("service-specific rule should shadow global error rule, got %s", resp.Status)
	}
	// SQS still hits the global rule.
	resp = do(t, http.MethodGet, base+"/aws/?Action=ListQueues", nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("global rule should still fire for sqs, got %s", resp.Status)
	}
}

func TestNamespaceScopingViaAPI(t *testing.T) {
	base := boot(t)
	createRule(t, base, map[string]any{
		"namespace": "team-a", "error_rate": 1.0,
	})

	// No header → rule does not apply.
	resp := putBucket(t, base, "chaos-ns-plain", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unscoped request should pass, got %s", resp.Status)
	}
	// Matching namespace → fault.
	resp = putBucket(t, base, "chaos-ns-hit", map[string]string{"X-Nimbus-Namespace": "team-a"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("namespaced request should be faulted, got %s", resp.Status)
	}
	// Other namespace → pass.
	resp = putBucket(t, base, "chaos-ns-other", map[string]string{"X-Nimbus-Namespace": "team-b"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("other namespace should pass, got %s", resp.Status)
	}
}

func createScenario(t *testing.T, base string, scenario map[string]any) map[string]any {
	t.Helper()
	resp := do(t, http.MethodPost, base+"/api/v1/chaos/scenarios", scenario, nil)
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("create scenario: status %s: %s", resp.Status, body)
	}
	return readJSON(t, resp)
}

func TestStatefulScenarioOrderedTransitionsAndReset(t *testing.T) {
	base := boot(t)
	created := createScenario(t, base, map[string]any{
		"name": "s3-transient-outage", "provider": "aws", "service": "s3",
		"steps": []map[string]any{
			{"name": "healthy", "calls": 2},
			{"name": "outage", "calls": 1, "status": 503, "body": `{"error":"planned outage"}`},
			{"name": "healed", "calls": 1},
		},
	})
	id := int64(created["id"].(float64))

	wantStatuses := []int{http.StatusOK, http.StatusOK, http.StatusServiceUnavailable, http.StatusOK, http.StatusOK}
	for index, want := range wantStatuses {
		resp := putBucket(t, base, fmt.Sprintf("scenario-order-%d", index), nil)
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("call %d status = %d, want %d: %s", index+1, resp.StatusCode, want, body)
		}
		if index == 2 {
			if resp.Header.Get("X-Nimbus-Scenario") != "s3-transient-outage" ||
				resp.Header.Get("X-Nimbus-Scenario-Step") != "outage" {
				t.Fatalf("fault response did not identify scenario transition: %#v", resp.Header)
			}
			if !bytes.Contains(body, []byte("planned outage")) {
				t.Fatalf("fault body = %s", body)
			}
		}
	}

	resp := do(t, http.MethodGet, base+"/api/v1/chaos/scenarios", nil, nil)
	listed := readJSON(t, resp)["scenarios"].([]any)
	state := listed[0].(map[string]any)["state"].(map[string]any)
	if state["completed"] != true || state["total_calls"].(float64) != 4 {
		t.Fatalf("completed scenario state = %#v", state)
	}

	resp = do(t, http.MethodPost, fmt.Sprintf("%s/api/v1/chaos/scenarios/%d/reset", base, id), nil, nil)
	reset := readJSON(t, resp)
	resetState := reset["state"].(map[string]any)
	if resetState["completed"] != false || resetState["total_calls"].(float64) != 0 || resetState["transition"] != "healthy" {
		t.Fatalf("reset scenario state = %#v", resetState)
	}
	resp = putBucket(t, base, "scenario-after-reset", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first step after reset = %s", resp.Status)
	}
}

func TestStatefulScenarioCRUDValidationAndRepeat(t *testing.T) {
	base := boot(t)
	created := createScenario(t, base, map[string]any{
		"name": "repeat-throttle", "provider": "aws", "service": "s3", "repeat": true,
		"steps": []map[string]any{
			{"name": "pass", "calls": 1},
			{"name": "throttle", "calls": 1, "status": 429},
		},
	})
	id := int64(created["id"].(float64))
	for index, want := range []int{200, 429, 200, 429} {
		resp := putBucket(t, base, fmt.Sprintf("scenario-repeat-%d", index), nil)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("repeat call %d = %s, want %d", index+1, resp.Status, want)
		}
		if want == 429 && resp.Header.Get("Retry-After") != "1" {
			t.Fatalf("repeat throttle missing Retry-After: %#v", resp.Header)
		}
	}

	resp := do(t, http.MethodPatch, fmt.Sprintf("%s/api/v1/chaos/scenarios/%d", base, id), map[string]any{"enabled": false}, nil)
	patched := readJSON(t, resp)
	if patched["enabled"] != false {
		t.Fatalf("patched scenario = %#v", patched)
	}
	resp = putBucket(t, base, "scenario-disabled", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("disabled scenario should pass through, got %s", resp.Status)
	}

	resp = do(t, http.MethodPost, base+"/api/v1/chaos/scenarios", map[string]any{
		"name": "invalid", "steps": []map[string]any{{"name": "bad", "calls": 1, "status": 200}},
	}, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("success short-circuit status should be rejected, got %s", resp.Status)
	}

	resp = do(t, http.MethodDelete, fmt.Sprintf("%s/api/v1/chaos/scenarios/%d", base, id), nil, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete scenario = %s", resp.Status)
	}
}

func TestStatefulScenarioRejectsUnsafeResponseHeaders(t *testing.T) {
	base := boot(t)
	for _, header := range []map[string]string{
		{"Bad Header": "value"},
		{"Set-Cookie": "nim_sess=forged"},
		{"X-Nimbus-Test": "line\nvalue"},
		{" X-Nimbus-Test": "value"},
	} {
		resp := do(t, http.MethodPost, base+"/api/v1/chaos/scenarios", map[string]any{
			"name": "invalid-header", "provider": "aws", "service": "s3",
			"steps": []map[string]any{{"name": "fault", "calls": 1, "status": 503, "headers": header}},
		}, nil)
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "headers") {
			t.Fatalf("unsafe header %#v response = %s %s", header, resp.Status, body)
		}
	}
}

func TestClockFreezeReflectedInCreatedAt(t *testing.T) {
	base := boot(t)
	frozen := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

	// Always restore the legacy test clock seam after this package's tests.
	t.Cleanup(func() {
		req, _ := http.NewRequest(http.MethodDelete, base+"/api/v1/chaos/clock", nil)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
		}
	})

	resp := do(t, http.MethodPost, base+"/api/v1/chaos/clock", map[string]any{
		"frozen": true, "time": frozen.Format(time.RFC3339),
	}, nil)
	status := readJSON(t, resp)
	if status["frozen"] != true {
		t.Fatalf("clock should report frozen: %v", status)
	}
	got, err := time.Parse(time.RFC3339Nano, status["time"].(string))
	if err != nil || !got.Equal(frozen) {
		t.Fatalf("clock time = %v (err %v), want %v", status["time"], err, frozen)
	}

	// A resource created through the API must carry the frozen created_at.
	resp = putBucket(t, base, "chaos-frozen-bucket", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT bucket: status %s", resp.Status)
	}
	resp = do(t, http.MethodGet, base+"/api/v1/resources?provider=aws&service=s3", nil, nil)
	list := readJSON(t, resp)
	resources := list["resources"].([]any)
	if len(resources) == 0 {
		t.Fatal("expected the bucket in the resource registry")
	}
	createdAt := resources[0].(map[string]any)["created_at"].(string)
	ts, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil || !ts.Equal(frozen) {
		t.Fatalf("created_at = %q (err %v), want frozen %v", createdAt, err, frozen)
	}

	// Reset → real time again.
	resp = do(t, http.MethodDelete, base+"/api/v1/chaos/clock", nil, nil)
	status = readJSON(t, resp)
	if status["frozen"] != false {
		t.Fatalf("clock should be reset: %v", status)
	}
	resp = putBucket(t, base, "chaos-realtime-bucket", nil)
	resp.Body.Close()
	resp = do(t, http.MethodGet, base+"/api/v1/resources?provider=aws&service=s3&q=realtime", nil, nil)
	list = readJSON(t, resp)
	createdAt = list["resources"].([]any)[0].(map[string]any)["created_at"].(string)
	ts, _ = time.Parse(time.RFC3339Nano, createdAt)
	if ts.Before(time.Now().Add(-time.Minute)) {
		t.Fatalf("created_at after reset should be ~now, got %v", ts)
	}
}

func TestMain(m *testing.M) {
	// Belt-and-braces: guarantee the real clock even if a test aborts.
	code := m.Run()
	db.NowFunc = func() time.Time { return time.Now().UTC() }
	os.Exit(code)
}
