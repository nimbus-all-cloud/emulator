package gcp

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

// newTestEnv builds an in-memory store, applies all GCP migrations and
// wires the gateway router exactly as cmd/server does.
func newTestEnv(t *testing.T) (*db.Store, http.Handler) {
	t.Helper()
	store, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	deps := gateway.Deps{Store: store}
	services := Services(deps)
	var migrations []db.Migration
	for _, svc := range services {
		migrations = append(migrations, svc.Migrations()...)
	}
	if err := store.ApplyMigrations(migrations); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	router := gateway.NewRouter(deps)
	for _, svc := range services {
		router.RegisterHTTP(svc)
	}
	return store, router
}

func doReq(t *testing.T, h http.Handler, method, path string, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v\nbody: %s", err, rec.Body.String())
	}
	return out
}

// decodeResults unmarshals a JSON array response (Firestore runQuery).
func decodeResults(t *testing.T, body []byte, out *[]map[string]any) {
	t.Helper()
	if err := json.Unmarshal(body, out); err != nil {
		t.Fatalf("response is not a JSON array: %v\nbody: %s", err, body)
	}
}

func TestServicesShape(t *testing.T) {
	services := Services(gateway.Deps{})
	if len(services) != 7 {
		t.Fatalf("expected 7 services, got %d", len(services))
	}
	want := []string{"pubsub", "firestore", "secretmanager", "run", "sql", "gke", "storage"}
	for i, name := range want {
		if services[i].Name() != name {
			t.Errorf("service %d: want %q, got %q", i, name, services[i].Name())
		}
		if services[i].Provider() != "gcp" {
			t.Errorf("service %q: provider must be gcp", name)
		}
		if len(services[i].Migrations()) == 0 {
			t.Errorf("service %q: no migrations", name)
		}
	}
}

// TestExternalRowVisibility verifies the addendum-A contract: a minimal row
// inserted directly into a primary table (terraform import style) appears
// in list responses.
func TestExternalRowVisibility(t *testing.T) {
	store, h := newTestEnv(t)

	// Insert a minimal bucket row directly (name + timestamps only).
	_, err := store.DB().Exec(
		`INSERT INTO gcp_gcs_buckets(name, region, attributes, created_at, updated_at)
		 VALUES ('imported-bucket', '', '{}', '2024-01-01T00:00:00Z', '2024-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatalf("insert external row: %v", err)
	}
	rec := doReq(t, h, "GET", "/gcp/storage/v1/b?project=nimbus-project", "", nil)
	if rec.Code != 200 {
		t.Fatalf("list buckets: %d %s", rec.Code, rec.Body.String())
	}
	out := decodeJSON(t, rec)
	items, _ := out["items"].([]any)
	found := false
	for _, it := range items {
		if m := it.(map[string]any); m["name"] == "imported-bucket" {
			found = true
			if m["kind"] != "storage#bucket" {
				t.Errorf("imported bucket missing canonical kind: %v", m)
			}
		}
	}
	if !found {
		t.Errorf("externally inserted bucket not listed: %s", rec.Body.String())
	}
}
