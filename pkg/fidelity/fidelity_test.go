package fidelity

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/sanitize"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

func fidelityStore(t *testing.T) *db.Store {
	t.Helper()
	store, err := db.Open(db.Config{Ephemeral: true, SQLitePath: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	migrations := append([]db.Migration{}, workspaces.Migrations()...)
	migrations = append(migrations, Migrations(store)...)
	if err := store.ApplyMigrations(migrations); err != nil {
		store.Close()
		t.Fatalf("apply migrations: %v", err)
	}
	if _, err := store.DB().Exec(`CREATE TABLE IF NOT EXISTS aws_s3_buckets (
		workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '',
		attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT, updated_at TEXT,
		PRIMARY KEY(workspace,name))`); err != nil {
		store.Close()
		t.Fatalf("create native table: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func fidelityEngine(t *testing.T, store *db.Store, options ...Option) *Engine {
	t.Helper()
	engine, err := New(store, slog.New(slog.NewTextHandler(io.Discard, nil)), options...)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	t.Cleanup(engine.Close)
	return engine
}

func fidelityContext() context.Context {
	ctx := workspacectx.With(context.Background(), workspacectx.DefaultName)
	return workspacectx.WithIdentity(ctx, workspacectx.Identity{Principal: "tester", Role: "admin"})
}

func TestCassetteRoundTripResanitizesImportedInteraction(t *testing.T) {
	store := fidelityStore(t)
	engine := fidelityEngine(t, store)
	ctx := fidelityContext()
	capture, err := engine.CreateCapture(ctx, CaptureInput{Name: "real-s3", Source: "external", Provider: "aws", Service: "s3"})
	if err != nil {
		t.Fatal(err)
	}
	requestPayload := sanitize.PayloadBody([]byte(`{"password":"cloud-secret","value":"safe"}`), "application/json")
	responsePayload := sanitize.PayloadBody([]byte(`{"token":"reply-secret","ok":true}`), "application/json")
	interaction, err := engine.AppendInteraction(ctx, capture.ID, Interaction{
		Source: "external", Provider: "aws", Service: "s3", Method: http.MethodGet, Path: "/bucket",
		Query:          "X-Amz-Credential=credential&safe=yes",
		RequestHeaders: map[string][]string{"Authorization": {"Bearer private"}, "Content-Type": {"application/json"}},
		Request:        requestPayload, ResponseStatus: http.StatusOK,
		ResponseHeaders: map[string][]string{"Set-Cookie": {"session=private"}, "Content-Type": {"application/json"}},
		Response:        responsePayload,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(interaction.Request.Text, "cloud-secret") || strings.Contains(interaction.Response.Text, "reply-secret") {
		t.Fatalf("secret persisted in interaction: %+v", interaction)
	}
	if _, ok := interaction.RequestHeaders["Authorization"]; ok {
		t.Fatalf("authorization header persisted: %+v", interaction.RequestHeaders)
	}
	if !strings.Contains(interaction.Query, "%5BREDACTED%5D") {
		t.Fatalf("signed query was not redacted: %q", interaction.Query)
	}
	if _, err := engine.StopCapture(ctx, capture.ID); err != nil {
		t.Fatal(err)
	}
	cassette, err := engine.ExportCassette(ctx, capture.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cassette.Format != "nimbus-cassette-v1" || cassette.Capture.Workspace != "" || cassette.Interactions[0].Workspace != "" {
		t.Fatalf("unsafe cassette ownership envelope: %+v", cassette)
	}
	rawCassette, err := json.Marshal(cassette)
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Capture      map[string]any   `json:"capture"`
		Interactions []map[string]any `json:"interactions"`
	}
	if err := json.Unmarshal(rawCassette, &envelope); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"id", "workspace", "created_by"} {
		if _, exists := envelope.Capture[field]; exists {
			t.Fatalf("cassette capture serialized ownership field %q: %s", field, rawCassette)
		}
	}
	for _, field := range []string{"id", "workspace", "capture_id"} {
		if _, exists := envelope.Interactions[0][field]; exists {
			t.Fatalf("cassette interaction serialized ownership field %q: %s", field, rawCassette)
		}
	}
	cassette.Capture.Name = "real-s3-copy"
	imported, err := engine.ImportCassette(ctx, cassette)
	if err != nil {
		t.Fatal(err)
	}
	if imported.Status != "stopped" || imported.InteractionCount != 1 {
		t.Fatalf("imported capture = %+v", imported)
	}
}

func TestStructuralDiffIgnoreAndUnorderedPointers(t *testing.T) {
	capture := Capture{IgnoreJSONPaths: []string{"/timestamp"}, UnorderedJSONPaths: []string{"/items"}}
	expected := sanitize.PayloadBody([]byte(`{"timestamp":"old","items":[{"id":2},{"id":1}],"value":3}`), "application/json")
	actual := sanitize.PayloadBody([]byte(`{"value":3,"items":[{"id":1},{"id":2}],"timestamp":"new"}`), "application/json")
	if differences := comparePayload(expected, actual, capture); len(differences) != 0 {
		t.Fatalf("equivalent structural bodies differ: %+v", differences)
	}
	actual = sanitize.PayloadBody([]byte(`{"value":4,"items":[{"id":1},{"id":2}],"timestamp":"new"}`), "application/json")
	differences := comparePayload(expected, actual, capture)
	if len(differences) != 1 || differences[0].Path != "/value" || differences[0].Kind != "changed" {
		t.Fatalf("differences = %+v", differences)
	}
}

func TestDecodeJSONRejectsTrailingGarbage(t *testing.T) {
	if _, err := decodeJSON(`{"ok":true} trailing`); err == nil {
		t.Fatal("trailing non-JSON data should fail decoding")
	}
}

func completedFixtureReplay(t *testing.T, engine *Engine, ctx context.Context, name string) ReplayRun {
	t.Helper()
	capture, err := engine.CreateCapture(ctx, CaptureInput{Name: name, Source: "external", Provider: "aws", Service: "s3"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.AppendInteraction(ctx, capture.ID, Interaction{
		Source: "external", Provider: "aws", Service: "s3", Method: http.MethodGet, Path: "/fixture",
		Query: "X-Amz-Credential=private&safe=yes", RequestHeaders: map[string][]string{"Authorization": {"private"}},
		Request:        sanitize.PayloadBody([]byte(`{"password":"private","safe":true}`), "application/json"),
		ResponseStatus: http.StatusOK, ResponseHeaders: map[string][]string{"Content-Type": {"application/json"}},
		Response: sanitize.PayloadBody([]byte(`{"ok":true}`), "application/json"), DurationMS: 37,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.StopCapture(ctx, capture.ID); err != nil {
		t.Fatal(err)
	}
	run, err := engine.createReplayRun(ctx, capture, true, "fixture-test")
	if err != nil {
		t.Fatal(err)
	}
	run.Status, run.Total, run.Matched = "completed", 1, 1
	run, err = engine.finishReplayRun(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func TestReviewedReplayPromotionIsDeterministicSanitizedAndIsolated(t *testing.T) {
	store := fidelityStore(t)
	engine := fidelityEngine(t, store)
	ctx := fidelityContext()
	run := completedFixtureReplay(t, engine, ctx, "reviewed-s3")
	fixture, err := engine.PromoteReplay(ctx, run.ID, FixtureInput{Name: "aws-s3-reviewed", Reviewed: true})
	if err != nil {
		t.Fatal(err)
	}
	if fixture.Format != fixtureFormat || fixture.InteractionCount != 1 || fixture.ReviewedBy != "tester" {
		t.Fatalf("fixture metadata = %+v", fixture)
	}
	var document map[string]any
	if err := json.Unmarshal(fixture.Document, &document); err != nil {
		t.Fatal(err)
	}
	interactions := document["interactions"].([]any)
	interaction := interactions[0].(map[string]any)
	for _, field := range []string{"id", "workspace", "capture_id", "captured_at", "duration_ms"} {
		if _, exists := interaction[field]; exists {
			t.Fatalf("volatile field %q was promoted: %s", field, fixture.Document)
		}
	}
	if strings.Contains(string(fixture.Document), "private") {
		t.Fatalf("secret escaped sanitization: %s", fixture.Document)
	}
	listed, err := engine.ListFixtures(ctx, 10)
	if err != nil || len(listed) != 1 || listed[0].ID != fixture.ID {
		t.Fatalf("list fixtures = %+v, %v", listed, err)
	}
	other := workspacectx.With(context.Background(), "other")
	if _, err := engine.GetFixture(other, fixture.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cross-workspace fixture lookup error = %v", err)
	}
	if deleted, err := engine.DeleteFixture(ctx, fixture.ID); err != nil || !deleted {
		t.Fatalf("delete fixture = %v, %v", deleted, err)
	}
}

func TestReplayPromotionRequiresExplicitReviewAndPerfectEvidence(t *testing.T) {
	store := fidelityStore(t)
	engine := fidelityEngine(t, store)
	ctx := fidelityContext()
	run := completedFixtureReplay(t, engine, ctx, "promotion-gates")
	if _, err := engine.PromoteReplay(ctx, run.ID, FixtureInput{Name: "not-reviewed"}); err == nil {
		t.Fatal("unreviewed evidence was promoted")
	}
	run.Matched, run.Mismatched = 0, 1
	if _, err := engine.finishReplayRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.PromoteReplay(ctx, run.ID, FixtureInput{Name: "mismatch", Reviewed: true}); err == nil {
		t.Fatal("mismatched evidence was promoted")
	}
}

func TestExternalReplayHeaderCannotSuppressCapture(t *testing.T) {
	store := fidelityStore(t)
	engine := fidelityEngine(t, store)
	ctx := fidelityContext()
	capture, err := engine.CreateCapture(ctx, CaptureInput{Name: "header-evasion", Provider: "aws", Service: "s3"})
	if err != nil {
		t.Fatal(err)
	}
	handler := engine.Interceptor()("aws", "s3", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	request := httptest.NewRequest(http.MethodGet, "http://nimbus/bucket", nil).WithContext(ctx)
	request.Header.Set("X-Nimbus-Fidelity-Replay", "forged")
	handler.ServeHTTP(httptest.NewRecorder(), request)
	interactions, err := engine.ListInteractions(ctx, capture.ID)
	if err != nil || len(interactions) != 1 {
		t.Fatalf("forged header suppressed capture: interactions=%+v err=%v", interactions, err)
	}
}

func inventory(resources ...InventoryResource) Inventory {
	return Inventory{Format: "nimbus-inventory-v1", GeneratedAt: time.Now().UTC().Format(time.RFC3339), Resources: resources}
}

func TestPushReplicationSanitizeConflictAndPrune(t *testing.T) {
	store := fidelityStore(t)
	engine := fidelityEngine(t, store)
	ctx := fidelityContext()
	prune := true
	source, err := engine.CreateSource(ctx, ReplicationSourceInput{Name: "collector", Mode: "push", Prune: prune})
	if err != nil {
		t.Fatal(err)
	}
	run, err := engine.PushInventory(ctx, source.ID, inventory(InventoryResource{
		ExternalID: "cloud/bucket/one", Provider: "aws", Service: "s3", Type: "bucket", Name: "mirror-one",
		Region: "us-east-1", Attributes: map[string]any{"password": "do-not-store", "tag": "one"},
	}))
	if err != nil || run.Imported != 1 || run.RegistryOnly != 0 {
		t.Fatalf("first replication run=%+v err=%v", run, err)
	}
	resource, err := store.GetResourceContext(ctx, "aws/s3/bucket/mirror-one")
	if err != nil || resource == nil || strings.Contains(resource.Attributes, "do-not-store") || !strings.Contains(resource.Attributes, "[REDACTED]") {
		t.Fatalf("sanitized mirrored resource=%+v err=%v", resource, err)
	}
	var native int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM aws_s3_buckets WHERE workspace='default' AND name='mirror-one'`).Scan(&native); err != nil || native != 1 {
		t.Fatalf("native hydration count=%d err=%v", native, err)
	}

	run, err = engine.PushInventory(ctx, source.ID, inventory())
	if err != nil || run.Pruned != 1 {
		t.Fatalf("prune run=%+v err=%v", run, err)
	}
	if resource, _ := store.GetResourceContext(ctx, "aws/s3/bucket/mirror-one"); resource != nil {
		t.Fatalf("pruned registry resource remains: %+v", resource)
	}
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM aws_s3_buckets WHERE workspace='default' AND name='mirror-one'`).Scan(&native); err != nil || native != 0 {
		t.Fatalf("pruned native count=%d err=%v", native, err)
	}

	if err := store.RegisterResourceContext(ctx, db.Resource{Provider: "aws", Service: "s3", Type: "bucket", Name: "local", Attributes: `{"owner":"local"}`}); err != nil {
		t.Fatal(err)
	}
	conflictSource, err := engine.CreateSource(ctx, ReplicationSourceInput{Name: "conflicts", Mode: "push"})
	if err != nil {
		t.Fatal(err)
	}
	run, err = engine.PushInventory(ctx, conflictSource.ID, inventory(InventoryResource{
		ExternalID: "cloud/bucket/local", Provider: "aws", Service: "s3", Type: "bucket", Name: "local", Attributes: map[string]any{"owner": "remote"},
	}))
	if err != nil || run.Conflicted != 1 || run.Imported != 0 {
		t.Fatalf("conflict run=%+v err=%v", run, err)
	}
	resource, _ = store.GetResourceContext(ctx, "aws/s3/bucket/local")
	if resource == nil || !strings.Contains(resource.Attributes, "local") {
		t.Fatalf("skip conflict overwrote local resource: %+v", resource)
	}
}

func TestPullReplicationAuthorizationRedactionRedirectAndLease(t *testing.T) {
	store := fidelityStore(t)
	t.Setenv("NIMBUS_REPLICATION_ALLOW_PRIVATE", "0")
	requested := make(chan string, 2)
	release := make(chan struct{})
	var once sync.Once
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		requested <- request.Header.Get("Authorization")
		once.Do(func() { <-release })
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(inventory(InventoryResource{
			ExternalID: "remote/one", Provider: "gcp", Service: "custom", Type: "thing", Name: "remote-one",
			Attributes: map[string]any{"client_secret": "never-persist"},
		}))
	}))
	defer server.Close()
	engine := fidelityEngine(t, store, WithHTTPClient(server.Client()))
	ctx := fidelityContext()
	t.Setenv("NIMBUS_REPLICATION_AUTH_TEST", "Bearer pull-secret")
	source, err := engine.CreateSource(ctx, ReplicationSourceInput{
		Name: "pull", Mode: "pull", URL: server.URL, AuthorizationEnv: "NIMBUS_REPLICATION_AUTH_TEST", IntervalSeconds: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	if source.AuthorizationEnv != "" || !source.AuthorizationConfigured {
		t.Fatalf("authorization reference leaked or flag missing: %+v", source)
	}
	missingAuth, err := engine.CreateSource(ctx, ReplicationSourceInput{
		Name: "missing-auth", Mode: "pull", URL: server.URL,
		AuthorizationEnv: "NIMBUS_REPLICATION_AUTH_MISSING", IntervalSeconds: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	if run, pullErr := engine.PullSource(ctx, missingAuth.ID); pullErr == nil ||
		strings.Contains(pullErr.Error(), "NIMBUS_REPLICATION_AUTH_MISSING") ||
		len(run.ErrorItems) == 0 || strings.Contains(run.ErrorItems[0].Error, "NIMBUS_REPLICATION_AUTH_MISSING") {
		t.Fatalf("authorization reference leaked through pull evidence: run=%+v err=%v", run, pullErr)
	}
	type result struct {
		run ReplicationRun
		err error
	}
	first := make(chan result, 1)
	go func() {
		run, err := engine.PullSource(ctx, source.ID)
		first <- result{run, err}
	}()
	select {
	case got := <-requested:
		if got != "Bearer pull-secret" {
			t.Fatalf("pull authorization=%q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("pull did not reach collector")
	}
	if _, err := engine.PullSource(ctx, source.ID); !errors.Is(err, ErrSourceBusy) {
		t.Fatalf("concurrent pull error=%v, want ErrSourceBusy", err)
	}
	close(release)
	completed := <-first
	if completed.err != nil || completed.run.Imported != 1 || completed.run.RegistryOnly != 1 {
		t.Fatalf("pull run=%+v err=%v", completed.run, completed.err)
	}
	resource, _ := store.GetResourceContext(ctx, "gcp/custom/thing/remote-one")
	if resource == nil || strings.Contains(resource.Attributes, "never-persist") {
		t.Fatalf("pull secret persisted: %+v", resource)
	}
	if _, err := engine.CreateSource(ctx, ReplicationSourceInput{Name: "private", Mode: "pull", URL: "https://10.0.0.1/inventory", IntervalSeconds: 60}); err == nil {
		t.Fatal("private pull target should be denied")
	}
	t.Setenv("NIMBUS_REPLICATION_ALLOW_PRIVATE", "1")
	if _, err := engine.CreateSource(ctx, ReplicationSourceInput{Name: "special", Mode: "pull", URL: "https://192.0.2.1/inventory", IntervalSeconds: 60}); err == nil {
		t.Fatal("special-purpose pull target should remain denied when private collectors are allowed")
	}

	redirect := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		http.Redirect(w, request, server.URL, http.StatusFound)
	}))
	defer redirect.Close()
	redirectEngine := fidelityEngine(t, store, WithHTTPClient(redirect.Client()))
	redirectSource, err := redirectEngine.CreateSource(ctx, ReplicationSourceInput{Name: "redirect", Mode: "pull", URL: redirect.URL, IntervalSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	if run, err := redirectEngine.PullSource(ctx, redirectSource.ID); err == nil || run.Status != "failed" {
		t.Fatalf("redirect pull run=%+v err=%v", run, err)
	}
}

func TestInvalidInventoryDoesNotTruncateOrPrune(t *testing.T) {
	store := fidelityStore(t)
	engine := fidelityEngine(t, store)
	ctx := fidelityContext()
	source, err := engine.CreateSource(ctx, ReplicationSourceInput{Name: "strict", Mode: "push", Prune: true})
	if err != nil {
		t.Fatal(err)
	}
	valid := InventoryResource{
		ExternalID: "remote/original", Provider: "aws", Service: "custom", Type: "thing", Name: "original",
		Attributes: map[string]any{"safe": true},
	}
	if run, err := engine.PushInventory(ctx, source.ID, inventory(valid)); err != nil || run.Imported != 1 {
		t.Fatalf("seed inventory run=%+v err=%v", run, err)
	}
	invalid := valid
	invalid.ExternalID = strings.Repeat("x", 1025)
	if run, err := engine.PushInventory(ctx, source.ID, inventory(invalid)); err == nil || run.Status != "failed" {
		t.Fatalf("oversized inventory run=%+v err=%v", run, err)
	}
	if resource, err := store.GetResourceContext(ctx, "aws/custom/thing/original"); err != nil || resource == nil {
		t.Fatalf("invalid inventory pruned the prior mirror: resource=%+v err=%v", resource, err)
	}
	invalid = valid
	invalid.Name = "bad\tname"
	if run, err := engine.PushInventory(ctx, source.ID, inventory(invalid)); err == nil || run.Status != "failed" {
		t.Fatalf("control-character inventory run=%+v err=%v", run, err)
	}
}

func TestActiveReplicationLeaseIsRenewed(t *testing.T) {
	store := fidelityStore(t)
	engine := fidelityEngine(t, store)
	engine.leaseDuration = 120 * time.Millisecond
	engine.leaseRenewal = 20 * time.Millisecond
	ctx := fidelityContext()
	source, err := engine.CreateSource(ctx, ReplicationSourceInput{Name: "renew", Mode: "push"})
	if err != nil {
		t.Fatal(err)
	}
	leased, err := engine.acquireSource(ctx, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	var original string
	if err := store.DB().QueryRow(`SELECT lease_until FROM fidelity_replication_sources WHERE workspace='default' AND id=?`, source.ID).Scan(&original); err != nil {
		t.Fatal(err)
	}
	stop := engine.startSourceLeaseRenewal(leased)
	defer stop()
	deadline := time.Now().Add(time.Second)
	var renewed string
	for time.Now().Before(deadline) {
		if err := store.DB().QueryRow(`SELECT lease_until FROM fidelity_replication_sources WHERE workspace='default' AND id=?`, source.ID).Scan(&renewed); err != nil {
			t.Fatal(err)
		}
		if renewed != original {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if renewed == original {
		t.Fatal("active replication lease was not renewed")
	}
	originalAt, err := time.Parse(time.RFC3339Nano, original)
	if err != nil {
		t.Fatal(err)
	}
	renewedAt, err := time.Parse(time.RFC3339Nano, renewed)
	if err != nil || !renewedAt.After(originalAt) {
		t.Fatalf("renewed lease=%q original=%q err=%v", renewed, original, err)
	}
}

func TestReplayFailsWhenDiffEvidenceCannotBePersisted(t *testing.T) {
	store := fidelityStore(t)
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	engine := fidelityEngine(t, store, WithReplayHandler(handler))
	ctx := fidelityContext()
	capture, err := engine.CreateCapture(ctx, CaptureInput{Name: "persistence", Provider: "aws", Service: "s3"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.AppendInteraction(ctx, capture.ID, Interaction{
		Source: "emulator", Provider: "aws", Service: "s3", Method: http.MethodGet, Path: "/bucket",
		RequestHeaders: map[string][]string{}, Request: sanitize.PayloadBody(nil, ""), ResponseStatus: http.StatusOK,
		ResponseHeaders: map[string][]string{"Content-Type": {"application/json"}},
		Response:        sanitize.PayloadBody([]byte(`{"ok":true}`), "application/json"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.StopCapture(ctx, capture.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`DROP TABLE fidelity_diffs`); err != nil {
		t.Fatal(err)
	}
	isolated := false
	run, err := engine.Replay(ctx, capture.ID, ReplayInput{Isolated: &isolated})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "failed" || run.Errors == 0 || !strings.Contains(run.Error, "persist replay diff") {
		t.Fatalf("replay did not surface evidence storage failure: %+v", run)
	}
}
