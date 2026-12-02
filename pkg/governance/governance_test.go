package governance

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

func governanceStore(t *testing.T) *db.Store {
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
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func testEngine(t *testing.T, store *db.Store, options ...Option) *Engine {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine, err := New(store, logger, options...)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	t.Cleanup(engine.Close)
	return engine
}

func defaultContext() context.Context {
	return workspacectx.With(context.Background(), workspacectx.DefaultName)
}

func TestResourceQuotaAdmissionCostAndLifecycleLedger(t *testing.T) {
	store := governanceStore(t)
	engine := testEngine(t, store)
	ctx := defaultContext()
	if _, err := engine.PutQuota(ctx, Quota{MaxResources: 1, MaxStorageBytes: 1024}, "admin"); err != nil {
		t.Fatalf("put quota: %v", err)
	}
	first := db.Resource{Provider: "aws", Service: "s3", Type: "bucket", Name: "one", Attributes: `{}`}
	if err := store.RegisterResourceContext(ctx, first); err != nil {
		t.Fatalf("register first resource: %v", err)
	}
	if err := store.RegisterResourceContext(ctx, db.Resource{Provider: "aws", Service: "s3", Type: "bucket", Name: "two"}); err == nil {
		t.Fatal("second resource should exceed max_resources")
	} else if quotaErr, ok := err.(*QuotaError); !ok || quotaErr.Name != "max_resources" {
		t.Fatalf("second resource error = %T %v", err, err)
	}
	if err := store.RegisterResourceContext(ctx, db.Resource{Provider: "aws", Service: "s3", Type: "bucket", Name: "one", Attributes: `{"sizeGb":10}`}); err != nil {
		t.Fatalf("updating existing resource should not consume another slot: %v", err)
	}
	resource, err := store.GetResourceContext(ctx, db.ResourceID("aws", "s3", "bucket", "one"))
	if err != nil || resource == nil || resource.CostMonthly <= 0 {
		t.Fatalf("resource cost was not estimated after admission: resource=%+v err=%v", resource, err)
	}
	if err := store.DeregisterResourceContext(ctx, "aws", "s3", "bucket", "one"); err != nil {
		t.Fatalf("deregister resource: %v", err)
	}
	rows, err := store.DB().Query(`SELECT action FROM governance_resource_events ORDER BY id`)
	if err != nil {
		t.Fatalf("query resource events: %v", err)
	}
	defer rows.Close()
	var actions []string
	for rows.Next() {
		var action string
		if err := rows.Scan(&action); err != nil {
			t.Fatal(err)
		}
		actions = append(actions, action)
	}
	if got := strings.Join(actions, ","); got != "create,update,delete" {
		t.Fatalf("resource lifecycle = %q", got)
	}

	if _, err := engine.PutQuota(ctx, Quota{MaxMonthlyCost: 1}, "admin"); err != nil {
		t.Fatalf("put cost quota: %v", err)
	}
	err = store.RegisterResourceContext(ctx, db.Resource{Provider: "aws", Service: "ec2", Type: "instance", Name: "expensive", Attributes: `{}`})
	if err == nil {
		t.Fatal("EC2 resource should exceed max_monthly_cost")
	}
	if quotaErr, ok := err.(*QuotaError); !ok || quotaErr.Name != "max_monthly_cost" {
		t.Fatalf("cost error = %T %v", err, err)
	}

	if _, err := engine.PutQuota(ctx, Quota{MaxStorageBytes: 1}, "admin"); err != nil {
		t.Fatalf("put storage quota: %v", err)
	}
	err = store.RegisterResourceContext(ctx, db.Resource{Provider: "aws", Service: "s3", Type: "bucket", Name: "too-large"})
	if err == nil {
		t.Fatal("resource should exceed max_storage_bytes")
	}
	if quotaErr, ok := err.(*QuotaError); !ok || quotaErr.Name != "max_storage_bytes" {
		t.Fatalf("storage error = %T %v", err, err)
	}
}

func TestRateLimitLocksAndUsageMetering(t *testing.T) {
	store := governanceStore(t)
	engine := testEngine(t, store)
	ctx := workspacectx.WithIdentity(defaultContext(), workspacectx.Identity{Principal: "alice", Role: "developer"})
	if _, err := engine.PutQuota(ctx, Quota{MaxRequestsPerMinute: 2}, "admin"); err != nil {
		t.Fatalf("put quota: %v", err)
	}
	lock, err := engine.CreateLock(ctx, lockInput{Provider: "aws", Service: "s3", PathPattern: "/locked/*", Owner: "bob", TTLSeconds: 60})
	if err != nil {
		t.Fatalf("create lock: %v", err)
	}
	handler := engine.Interceptor()("aws", "s3", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	request := httptest.NewRequest(http.MethodPost, "http://nimbus/locked/item", strings.NewReader("payload"))
	request = request.WithContext(ctx)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusLocked {
		t.Fatalf("non-owner mutation status = %d, want 423", response.Code)
	}

	request = httptest.NewRequest(http.MethodPost, "http://nimbus/locked/item", nil).WithContext(ctx)
	request.Header.Set(LockOwnerHeader, "bob")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("owner mutation status = %d, want 204", response.Code)
	}

	request = httptest.NewRequest(http.MethodGet, "http://nimbus/open", nil).WithContext(ctx)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("third request status = %d, want 429", response.Code)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		var requests, errors int64
		err := store.DB().QueryRow(`SELECT COALESCE(SUM(requests),0),COALESCE(SUM(errors),0) FROM governance_usage_daily`).Scan(&requests, &errors)
		if err == nil && requests == 3 && errors == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("usage did not flush: requests=%d errors=%d err=%v", requests, errors, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	deleted, err := engine.DeleteLock(ctx, lock.ID, "alice", false)
	if err != nil || deleted {
		t.Fatalf("non-owner delete = %v, %v", deleted, err)
	}
	deleted, err = engine.DeleteLock(ctx, lock.ID, "bob", false)
	if err != nil || !deleted {
		t.Fatalf("owner delete = %v, %v", deleted, err)
	}
}

func TestRetentionPolicyAndChargeback(t *testing.T) {
	store := governanceStore(t)
	engine := testEngine(t, store)
	ctx := defaultContext()
	old := time.Now().UTC().AddDate(0, 0, -60).Format(time.RFC3339Nano)
	recent := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano)
	for _, ts := range []string{old, recent} {
		if err := store.WriteAuditContext(ctx, db.AuditEntry{Ts: ts, Provider: "aws", Service: "s3", Action: "PUT /bucket", Status: 200}); err != nil {
			t.Fatal(err)
		}
		if err := store.WriteRequestContext(ctx, db.RequestEntry{Ts: ts, Provider: "aws", Service: "s3", Method: "PUT", Path: "/bucket", Status: 200}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := engine.PutQuota(ctx, Quota{AuditRetentionDays: 30, RequestRetentionDays: 30}, "admin"); err != nil {
		t.Fatal(err)
	}
	run, err := engine.RunRetention(ctx, "admin")
	if err != nil {
		t.Fatalf("run retention: %v", err)
	}
	if run.AuditDeleted != 1 || run.RequestsDeleted != 1 {
		t.Fatalf("retention counts = %+v", run)
	}
	if err := store.RegisterResourceContext(ctx, db.Resource{Provider: "aws", Service: "s3", Type: "bucket", Name: "metered"}); err != nil {
		t.Fatal(err)
	}
	report, err := engine.Usage(ctx, time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02"), time.Now().UTC().Format("2006-01-02"), false)
	if err != nil {
		t.Fatalf("usage report: %v", err)
	}
	if len(report.Chargeback) != 1 || report.Chargeback[0].Workspace != "default" || report.Chargeback[0].WorkspaceHours <= 0 {
		t.Fatalf("chargeback = %+v", report.Chargeback)
	}
}

func TestSIEMSignedDeliveryCursorRetryLedgerAndRedaction(t *testing.T) {
	store := governanceStore(t)
	const secret = "support-bundle-must-not-contain-this-secret"
	const authorization = "Bearer support-bundle-must-not-contain-this-token"
	received := make(chan struct {
		body      []byte
		signature string
		auth      string
	}, 2)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		received <- struct {
			body      []byte
			signature string
			auth      string
		}{body, request.Header.Get("X-Nimbus-Signature"), request.Header.Get("Authorization")}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer receiver.Close()
	engine := &Engine{
		store: store, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), httpClient: receiver.Client(),
		nodeID: "test-node", quotas: map[string]Quota{},
	}
	ctx := defaultContext()
	sink, err := engine.CreateSIEMSink(ctx, SIEMSinkInput{Name: "soc", URL: receiver.URL, Format: "json", Secret: secret, Authorization: authorization, BatchSize: 50})
	if err != nil {
		t.Fatalf("create SIEM sink: %v", err)
	}
	if !sink.SecretConfigured || !sink.AuthorizationConfigured {
		t.Fatalf("sink credentials flags missing: %+v", sink)
	}
	if err := store.WriteAuditContext(ctx, db.AuditEntry{Provider: "aws", Service: "s3", Action: "PUT /audit", Principal: "alice", Status: 200}); err != nil {
		t.Fatal(err)
	}
	engine.deliverSIEMOnce()
	select {
	case delivery := <-received:
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write(delivery.body)
		want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if delivery.signature != want {
			t.Fatalf("signature = %q, want %q", delivery.signature, want)
		}
		if delivery.auth != authorization {
			t.Fatalf("authorization = %q", delivery.auth)
		}
		if !bytes.Contains(delivery.body, []byte(`"action":"PUT /audit"`)) {
			t.Fatalf("unexpected SIEM body: %s", delivery.body)
		}
	case <-time.After(time.Second):
		t.Fatal("SIEM receiver did not receive batch")
	}
	updated, err := engine.getSink(ctx, "default", sink.ID)
	if err != nil || updated.CursorID == 0 || updated.LastError != "" {
		t.Fatalf("sink delivery state = %+v err=%v", updated, err)
	}
	deliveries, err := engine.ListSIEMDeliveries(ctx, sink.ID, 10)
	if err != nil || len(deliveries) != 1 || deliveries[0].Status != "delivered" {
		t.Fatalf("delivery ledger = %+v err=%v", deliveries, err)
	}

	bundle, err := engine.SupportBundle(ctx)
	if err != nil {
		t.Fatalf("support bundle: %v", err)
	}
	contents := unpackSupportBundle(t, bundle)
	if !strings.Contains(contents, "nimbus-support-v1") || !strings.Contains(contents, "siem-sinks-redacted.json") {
		t.Fatalf("support bundle missing manifest/files: %s", contents)
	}
	if strings.Contains(contents, secret) || strings.Contains(contents, authorization) {
		t.Fatal("support bundle leaked SIEM credentials")
	}
}

func TestSIEMRetryPreservesCursorUntilSuccessfulDelivery(t *testing.T) {
	store := governanceStore(t)
	attempt := 0
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempt++
		if attempt == 1 {
			http.Error(w, "temporary outage", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer receiver.Close()
	engine := &Engine{
		store: store, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), httpClient: receiver.Client(),
		nodeID: "retry-node", quotas: map[string]Quota{},
	}
	ctx := defaultContext()
	sink, err := engine.CreateSIEMSink(ctx, SIEMSinkInput{Name: "retry", URL: receiver.URL, Format: "json"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WriteAuditContext(ctx, db.AuditEntry{Provider: "aws", Service: "s3", Action: "PUT /retry", Status: 503}); err != nil {
		t.Fatal(err)
	}

	engine.deliverSIEMOnce()
	failed, err := engine.getSink(ctx, "default", sink.ID)
	if err != nil {
		t.Fatal(err)
	}
	if failed.CursorID != 0 || failed.Attempts != 1 || failed.NextAttemptAt == "" || failed.LastError == "" {
		t.Fatalf("failed delivery advanced or omitted retry state: %+v", failed)
	}
	deliveries, err := engine.ListSIEMDeliveries(ctx, sink.ID, 10)
	if err != nil || len(deliveries) != 1 || deliveries[0].Status != "failed" || deliveries[0].HTTPStatus != http.StatusServiceUnavailable {
		t.Fatalf("failed delivery ledger = %+v err=%v", deliveries, err)
	}

	if _, err := store.DB().Exec(`UPDATE governance_siem_sinks SET next_attempt_at='' WHERE id=?`, sink.ID); err != nil {
		t.Fatal(err)
	}
	engine.deliverSIEMOnce()
	succeeded, err := engine.getSink(ctx, "default", sink.ID)
	if err != nil {
		t.Fatal(err)
	}
	if succeeded.CursorID == 0 || succeeded.Attempts != 0 || succeeded.NextAttemptAt != "" || succeeded.LastError != "" {
		t.Fatalf("successful retry state = %+v", succeeded)
	}
	deliveries, err = engine.ListSIEMDeliveries(ctx, sink.ID, 10)
	if err != nil || len(deliveries) != 2 || deliveries[0].Status != "delivered" || deliveries[1].Status != "failed" {
		t.Fatalf("retry delivery ledger = %+v err=%v", deliveries, err)
	}
}

func unpackSupportBundle(t *testing.T, body []byte) string {
	t.Helper()
	reader, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("open support gzip: %v", err)
	}
	defer reader.Close()
	tarReader := tar.NewReader(reader)
	var output strings.Builder
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read support tar: %v", err)
		}
		output.WriteString(header.Name)
		entry, err := io.ReadAll(tarReader)
		if err != nil {
			t.Fatal(err)
		}
		output.Write(entry)
	}
	return output.String()
}
