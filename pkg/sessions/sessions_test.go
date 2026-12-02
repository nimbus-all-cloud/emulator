package sessions

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

func sessionStore(t *testing.T) (*db.Store, context.Context) {
	t.Helper()
	store, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyMigrations(workspaces.Migrations()); err != nil {
		store.Close()
		t.Fatal(err)
	}
	if err := store.ApplyMigrations(Migrations()); err != nil {
		store.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := workspacectx.With(context.Background(), "default")
	ctx = workspacectx.WithIdentity(ctx, workspacectx.Identity{Principal: "ci@example.test", Role: "developer"})
	return store, ctx
}

func TestSessionLifecycleTopologyAndEvidence(t *testing.T) {
	store, ctx := sessionStore(t)
	if err := store.RegisterResourceContext(ctx, db.Resource{
		Provider: "aws", Service: "s3", Type: "bucket", Name: "baseline", Attributes: `{}`,
	}); err != nil {
		t.Fatal(err)
	}
	manager := New(store)
	session, err := manager.Create(ctx, CreateInput{
		ID: "ci-42", Name: "pull request 42", Source: "github", Ref: "refs/pull/42/head",
		CommitSHA: "abc123", Metadata: json.RawMessage(`{"repository":"acme/infra"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if session.Status != "running" || session.CreatedBy != "ci@example.test" || session.BaselineResourceCount != 1 {
		t.Fatalf("created session = %+v", session)
	}
	if err := store.RegisterResourceContext(ctx, db.Resource{
		Provider: "aws", Service: "sqs", Type: "queue", Name: "jobs", Attributes: `{"visibility":30}`,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddLinkContext(ctx, "aws/s3/bucket/baseline", "aws/sqs/queue/jobs", "triggers"); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteRequestContext(ctx, db.RequestEntry{
		SessionID: "ci-42", RequestID: "req-1", Provider: "aws", Service: "sqs",
		Method: http.MethodPost, Path: "/aws", Status: http.StatusBadRequest, LatencyMs: 12,
		ResponseBody: `{"error":"invalid"}`,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteAuditContext(ctx, db.AuditEntry{
		SessionID: "ci-42", RequestID: "req-1", Provider: "aws", Service: "sqs",
		Action: "POST /aws", Status: http.StatusBadRequest,
	}); err != nil {
		t.Fatal(err)
	}
	exitCode := 1
	session, err = manager.Update(ctx, "ci-42", UpdateInput{Status: "failed", ExitCode: &exitCode, Summary: "probe failed"})
	if err != nil {
		t.Fatal(err)
	}
	if session.EndedAt == "" || session.FinalResourceCount != 2 || session.RequestCount != 1 || session.AuditCount != 1 {
		t.Fatalf("completed session = %+v", session)
	}
	if _, err := manager.Update(ctx, "ci-42", UpdateInput{Status: "running"}); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("terminal transition error = %v", err)
	}

	topology, err := manager.Topology(ctx, "ci-42")
	if err != nil {
		t.Fatal(err)
	}
	if len(topology.Diff.AddedResources) != 1 || topology.Diff.AddedResources[0].ID != "aws/sqs/queue/jobs" {
		t.Fatalf("topology diff = %+v", topology.Diff)
	}
	if len(topology.Diff.AddedLinks) != 1 {
		t.Fatalf("added links = %+v", topology.Diff.AddedLinks)
	}

	var evidence bytes.Buffer
	if err := manager.WriteEvidence(ctx, "ci-42", &evidence); err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(evidence.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	archive := tar.NewReader(gz)
	files := map[string][]byte{}
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		files[header.Name], err = io.ReadAll(archive)
		if err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"audit.json", "findings.sarif", "junit.xml", "manifest.json", "requests.json", "topology.json"}
	got := make([]string, 0, len(files))
	for name := range files {
		got = append(got, name)
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("evidence files = %v", got)
	}
	if !bytes.Contains(files["findings.sarif"], []byte("NIMBUS_HTTP_4XX")) ||
		!bytes.Contains(files["junit.xml"], []byte(`failures="1"`)) {
		t.Fatal("evidence did not include the failed request finding")
	}
}

func TestSessionRetentionCleanupRemovesCorrelatedLogs(t *testing.T) {
	store, ctx := sessionStore(t)
	manager := New(store)
	anchor := time.Date(2026, 8, 26, 12, 0, 0, 0, time.UTC)
	manager.now = func() time.Time { return anchor }
	if _, err := manager.Create(ctx, CreateInput{ID: "expired", Name: "expired", RetentionSeconds: 60}); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteRequestContext(ctx, db.RequestEntry{SessionID: "expired", Method: "GET", Path: "/aws", Status: 200}); err != nil {
		t.Fatal(err)
	}
	manager.now = func() time.Time { return anchor.Add(2 * time.Minute) }
	deleted, err := manager.Cleanup(ctx)
	if err != nil || deleted != 1 {
		t.Fatalf("cleanup = %d, %v", deleted, err)
	}
	if _, err := manager.Get(ctx, "expired"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after cleanup = %v", err)
	}
	requests, err := store.ListRequestsFilteredContext(ctx, 10, 0, db.RequestFilter{SessionID: "expired"})
	if err != nil || len(requests) != 0 {
		t.Fatalf("correlated requests after cleanup = %v, %v", requests, err)
	}
}

func TestSessionHTTPRoutes(t *testing.T) {
	store, _ := sessionStore(t)
	mux := http.NewServeMux()
	RegisterRoutes(mux, store, nil)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	response, err := http.Post(server.URL+"/api/v1/sessions", "application/json", strings.NewReader(`{"id":"route-test","name":"route test"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("create status = %d: %s", response.StatusCode, body)
	}

	request, _ := http.NewRequest(http.MethodPatch, server.URL+"/api/v1/sessions/route-test", strings.NewReader(`{"status":"passed","exit_code":0}`))
	request.Header.Set("Content-Type", "application/json")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("patch status = %d", response.StatusCode)
	}

	response, err = http.Get(server.URL + "/api/v1/sessions/route-test/evidence")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "application/gzip" {
		t.Fatalf("evidence response = %d %q", response.StatusCode, response.Header.Get("Content-Type"))
	}
}
