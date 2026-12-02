package pods

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

// newTestServer boots a pods API against a fresh temp-dir SQLite store.
func newTestServer(t *testing.T) (*httptest.Server, *db.Store) {
	t.Helper()
	st, err := db.Open(db.Config{SQLitePath: filepath.Join(t.TempDir(), "nimbus.db")})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.ApplyMigrations(Migrations(st.Dialect())); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	mux := http.NewServeMux()
	RegisterRoutes(mux, st)
	srv := httptest.NewServer(mux)
	t.Cleanup(func() {
		srv.Close()
		st.Close()
	})
	return srv, st
}

func do(t *testing.T, method, url string, body any, headers map[string]string) (int, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		switch b := body.(type) {
		case []byte:
			rdr = bytes.NewReader(b)
		default:
			data, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
			}
			rdr = bytes.NewReader(data)
		}
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, data
}

func savePod(t *testing.T, base, name, desc string) int {
	t.Helper()
	status, body := do(t, http.MethodPost, base+"/api/v1/pods",
		map[string]string{"name": name, "description": desc}, nil)
	if status >= 300 {
		t.Fatalf("save pod %s: status %d: %s", name, status, body)
	}
	return status
}

func lockPod(t *testing.T, base, name, owner string) int {
	t.Helper()
	status, _ := do(t, http.MethodPost, base+"/api/v1/pods/"+name+"/lock",
		map[string]any{"owner": owner, "ttl_s": 60}, nil)
	return status
}

// TestSaveMutateLoadRoundTrip: save → mutate live state → load restores the
// saved resources exactly.
func TestSaveMutateLoadRoundTrip(t *testing.T) {
	srv, st := newTestServer(t)
	mustRegister := func(name string) {
		t.Helper()
		if err := st.RegisterResource(db.Resource{
			Provider: "aws", Service: "s3", Type: "bucket", Name: name, Region: "us-east-1",
		}); err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
	}
	mustRegister("bucket-a")

	if got := savePod(t, srv.URL, "snap1", "round trip"); got != http.StatusCreated {
		t.Fatalf("first save status = %d, want 201", got)
	}

	// Mutate: delete the snapshotted bucket, add a new one.
	if err := st.DeregisterResource("aws", "s3", "bucket", "bucket-a"); err != nil {
		t.Fatalf("deregister: %v", err)
	}
	mustRegister("bucket-b")

	status, body := do(t, http.MethodPost, srv.URL+"/api/v1/pods/snap1/load?force=true", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("load status = %d: %s", status, body)
	}

	if r, err := st.GetResource("aws/s3/bucket/bucket-a"); err != nil || r == nil {
		t.Fatalf("bucket-a not restored: r=%v err=%v", r, err)
	}
	if r, err := st.GetResource("aws/s3/bucket/bucket-b"); err != nil || r != nil {
		t.Fatalf("bucket-b should have been wiped by load: r=%v err=%v", r, err)
	}
}

// TestSaveOverwrite: saving the same name twice updates the pod (200).
func TestSaveOverwrite(t *testing.T) {
	srv, _ := newTestServer(t)
	if got := savePod(t, srv.URL, "twice", "v1"); got != http.StatusCreated {
		t.Fatalf("first save = %d, want 201", got)
	}
	if got := savePod(t, srv.URL, "twice", "v2"); got != http.StatusOK {
		t.Fatalf("second save = %d, want 200", got)
	}
	status, body := do(t, http.MethodGet, srv.URL+"/api/v1/pods", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list = %d", status)
	}
	var resp struct {
		Pods []Pod `json:"pods"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(resp.Pods) != 1 || resp.Pods[0].Description != "v2" {
		t.Fatalf("list = %+v, want one pod with description v2", resp.Pods)
	}
	if resp.Pods[0].SizeBytes == 0 {
		t.Fatalf("size_bytes should be > 0")
	}
}

// TestDownload: GET blob is a gzipped SQLite image.
func TestDownload(t *testing.T) {
	srv, _ := newTestServer(t)
	savePod(t, srv.URL, "dl", "")
	status, body := do(t, http.MethodGet, srv.URL+"/api/v1/pods/dl", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("download = %d", status)
	}
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("blob is not gzip: %v", err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	if !strings.HasPrefix(string(raw), sqliteMagic) {
		t.Fatalf("gunzipped blob lacks SQLite header")
	}

	status, _ = do(t, http.MethodGet, srv.URL+"/api/v1/pods/nope", nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("missing pod download = %d, want 404", status)
	}
}

// TestPushPull: PUT an uploaded blob, GET it back byte-identical, reject
// non-snapshot uploads.
func TestPushPull(t *testing.T) {
	srv, _ := newTestServer(t)
	savePod(t, srv.URL, "src", "")
	_, blob := do(t, http.MethodGet, srv.URL+"/api/v1/pods/src", nil, nil)

	status, body := do(t, http.MethodPut, srv.URL+"/api/v1/pods/dst", blob,
		map[string]string{"Content-Type": "application/gzip"})
	if status != http.StatusCreated {
		t.Fatalf("push = %d: %s", status, body)
	}
	status, got := do(t, http.MethodGet, srv.URL+"/api/v1/pods/dst", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("pull = %d", status)
	}
	if !bytes.Equal(got, blob) {
		t.Fatalf("pulled blob differs from pushed blob (%d vs %d bytes)", len(got), len(blob))
	}

	// Garbage upload is rejected.
	status, _ = do(t, http.MethodPut, srv.URL+"/api/v1/pods/bad", []byte("not a snapshot"), nil)
	if status != http.StatusBadRequest {
		t.Fatalf("push garbage = %d, want 400", status)
	}
	// Pushed pod is loadable.
	status, body = do(t, http.MethodPost, srv.URL+"/api/v1/pods/dst/load?force=true", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("load pushed pod = %d: %s", status, body)
	}
}

// TestLoadRequiresLock: no lock held → 409, even with an owner header.
func TestLoadRequiresLock(t *testing.T) {
	srv, _ := newTestServer(t)
	savePod(t, srv.URL, "guarded", "")
	status, body := do(t, http.MethodPost, srv.URL+"/api/v1/pods/guarded/load", nil,
		map[string]string{OwnerHeader: "alice"})
	if status != http.StatusConflict {
		t.Fatalf("load without lock = %d, want 409 (%s)", status, body)
	}
}

// TestLockConflict: full lock lifecycle with contention.
func TestLockConflict(t *testing.T) {
	srv, st := newTestServer(t)
	savePod(t, srv.URL, "team", "")

	if got := lockPod(t, srv.URL, "team", "alice"); got != http.StatusOK {
		t.Fatalf("alice lock = %d, want 200", got)
	}
	// Lock is visible in the list with owner + expiry.
	status, body := do(t, http.MethodGet, srv.URL+"/api/v1/pods", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list = %d", status)
	}
	var resp struct {
		Pods []Pod `json:"pods"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Pods) != 1 || !resp.Pods[0].Locked || resp.Pods[0].Lock == nil ||
		resp.Pods[0].Lock.Owner != "alice" {
		t.Fatalf("list lock status = %+v", resp.Pods)
	}

	// Contention: bob cannot lock, load, or unlock.
	if got := lockPod(t, srv.URL, "team", "bob"); got != http.StatusConflict {
		t.Fatalf("bob lock = %d, want 409", got)
	}
	status, body = do(t, http.MethodPost, srv.URL+"/api/v1/pods/team/load", nil,
		map[string]string{OwnerHeader: "bob"})
	if status != http.StatusConflict {
		t.Fatalf("bob load = %d, want 409 (%s)", status, body)
	}
	status, _ = do(t, http.MethodDelete, srv.URL+"/api/v1/pods/team/load", nil, nil)
	if status != http.StatusMethodNotAllowed && status != http.StatusNotFound {
		// guard: load must not be deletable
		t.Fatalf("DELETE load = %d", status)
	}
	status, _ = do(t, http.MethodDelete, srv.URL+"/api/v1/pods/team/lock", nil,
		map[string]string{OwnerHeader: "bob"})
	if status != http.StatusConflict {
		t.Fatalf("bob unlock = %d, want 409", status)
	}

	// The owner can load and release.
	status, body = do(t, http.MethodPost, srv.URL+"/api/v1/pods/team/load", nil,
		map[string]string{OwnerHeader: "alice"})
	if status != http.StatusOK {
		t.Fatalf("alice load = %d: %s", status, body)
	}
	status, _ = do(t, http.MethodDelete, srv.URL+"/api/v1/pods/team/lock", nil,
		map[string]string{OwnerHeader: "alice"})
	if status != http.StatusNoContent {
		t.Fatalf("alice unlock = %d, want 204", status)
	}
	status, _ = do(t, http.MethodDelete, srv.URL+"/api/v1/pods/team/lock", nil,
		map[string]string{OwnerHeader: "alice"})
	if status != http.StatusNotFound {
		t.Fatalf("second unlock = %d, want 404", status)
	}

	// Sanity: resource state untouched by all the contention (empty DB).
	if n, err := st.CountResourcesByProvider(); err != nil || len(n) != 0 {
		t.Fatalf("resources = %v, %v; want empty", n, err)
	}
}

// TestForceBypass: ?force=true loads and unlocks without holding the lock.
func TestForceBypass(t *testing.T) {
	srv, _ := newTestServer(t)
	savePod(t, srv.URL, "f", "")
	if got := lockPod(t, srv.URL, "f", "alice"); got != http.StatusOK {
		t.Fatalf("lock = %d", got)
	}
	status, body := do(t, http.MethodPost, srv.URL+"/api/v1/pods/f/load?force=true", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("force load = %d: %s", status, body)
	}
	status, _ = do(t, http.MethodDelete, srv.URL+"/api/v1/pods/f/lock?force=true", nil, nil)
	if status != http.StatusNoContent {
		t.Fatalf("force unlock = %d, want 204", status)
	}
}

// TestLockExpiry: an expired lock no longer blocks another owner.
func TestLockExpiry(t *testing.T) {
	srv, _ := newTestServer(t)
	savePod(t, srv.URL, "exp", "")
	status, _ := do(t, http.MethodPost, srv.URL+"/api/v1/pods/exp/lock",
		map[string]any{"owner": "alice", "ttl_s": 0.05}, nil)
	if status != http.StatusOK {
		t.Fatalf("short lock = %d", status)
	}
	time.Sleep(120 * time.Millisecond)
	if got := lockPod(t, srv.URL, "exp", "bob"); got != http.StatusOK {
		t.Fatalf("bob lock after expiry = %d, want 200", got)
	}
}

// TestConcurrentLoadSingleFlight: concurrent loads serialize and all succeed.
func TestConcurrentLoadSingleFlight(t *testing.T) {
	srv, st := newTestServer(t)
	if err := st.RegisterResource(db.Resource{
		Provider: "aws", Service: "sqs", Type: "queue", Name: "q1",
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	savePod(t, srv.URL, "conc", "")
	// Diverge live state from the pod.
	if err := st.DeregisterResource("aws", "sqs", "queue", "q1"); err != nil {
		t.Fatalf("deregister: %v", err)
	}

	const n = 8
	var wg sync.WaitGroup
	statuses := make([]int, n)
	bodies := make([][]byte, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			statuses[i], bodies[i] = do(t, http.MethodPost,
				srv.URL+"/api/v1/pods/conc/load?force=true", nil, nil)
		}(i)
	}
	wg.Wait()
	for i := range statuses {
		if statuses[i] != http.StatusOK {
			t.Errorf("load %d status = %d: %s", i, statuses[i], bodies[i])
		}
	}
	if r, err := st.GetResource("aws/sqs/queue/q1"); err != nil || r == nil {
		t.Fatalf("q1 not restored after concurrent loads: r=%v err=%v", r, err)
	}
}

// TestDeletePod removes the pod and its lock.
func TestDeletePod(t *testing.T) {
	srv, _ := newTestServer(t)
	savePod(t, srv.URL, "gone", "")
	if got := lockPod(t, srv.URL, "gone", "alice"); got != http.StatusOK {
		t.Fatalf("lock = %d", got)
	}
	status, _ := do(t, http.MethodDelete, srv.URL+"/api/v1/pods/gone", nil, nil)
	if status != http.StatusNoContent {
		t.Fatalf("delete = %d, want 204", status)
	}
	status, _ = do(t, http.MethodDelete, srv.URL+"/api/v1/pods/gone", nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("second delete = %d, want 404", status)
	}
	status, body := do(t, http.MethodGet, srv.URL+"/api/v1/pods", nil, nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"pods":[]`) {
		t.Fatalf("list after delete = %d: %s", status, body)
	}
}

// TestLoadMissingPod: loading an unknown pod is a 404 (with force).
func TestLoadMissingPod(t *testing.T) {
	srv, _ := newTestServer(t)
	status, _ := do(t, http.MethodPost, srv.URL+"/api/v1/pods/ghost/load?force=true", nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("load ghost = %d, want 404", status)
	}
}

// TestValidateName covers the name guardrails.
func TestValidateName(t *testing.T) {
	for _, ok := range []string{"a", "team-1", "ws_carol", "snap.tar.gz"} {
		if err := validateName(ok); err != nil {
			t.Errorf("validateName(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"", "a/b", `a\b`, strings.Repeat("x", 200)} {
		if err := validateName(bad); err == nil {
			t.Errorf("validateName(%q) = nil, want error", bad)
		}
	}
}
