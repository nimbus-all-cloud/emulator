package aws

// Shared test harness: boots every AWS service behind the real gateway
// router with an in-memory SQLite store.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/dockerx"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

func newAWSHarness(t *testing.T) (*httptest.Server, *db.Store) {
	t.Helper()
	store, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	deps := gateway.Deps{
		Store:  store,
		Docker: &dockerx.Client{}, // unavailable → simulated mode
		Config: gateway.Config{Port: "1704", DefaultRegion: "us-east-1"},
	}
	services := Services(deps)
	var migrations []db.Migration
	for _, s := range services {
		migrations = append(migrations, s.Migrations()...)
	}
	if err := store.ApplyMigrations(migrations); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	router := gateway.NewRouter(deps)
	for _, s := range services {
		router.RegisterHTTP(s)
	}
	srv := httptest.NewServer(router)
	t.Cleanup(func() {
		srv.Close()
		store.Close()
	})
	return srv, store
}

// doReq issues one request and returns status + body.
func doReq(t *testing.T, method, rawURL string, headers map[string]string, body []byte) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, rawURL, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do %s %s: %v", method, rawURL, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// sigV4 is a dummy SigV4-style Authorization header (credential passthrough:
// any value is accepted) used to steer implicit routing to a service.
func sigV4(service string) map[string]string {
	return map[string]string{
		"Authorization": "AWS4-HMAC-SHA256 Credential=test/20240101/us-east-1/" + service + "/aws4_request, SignedHeaders=host, Signature=deadbeef",
	}
}

func formPost(t *testing.T, rawURL string, form map[string]string) (int, []byte) {
	t.Helper()
	vals := url.Values{}
	for k, v := range form {
		vals.Set(k, v)
	}
	return doReq(t, http.MethodPost, rawURL, map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
	}, []byte(vals.Encode()))
}

func jsonTarget(t *testing.T, url, target string, payload any) (int, []byte) {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return doReq(t, http.MethodPost, url, map[string]string{
		"Content-Type": "application/x-amz-json-1.1",
		"X-Amz-Target": target,
	}, b)
}
