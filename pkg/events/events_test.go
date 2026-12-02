package events

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

func testBus(t *testing.T, options ...Option) (*Bus, *db.Store) {
	t.Helper()
	store, err := db.Open(db.Config{SQLitePath: filepath.Join(t.TempDir(), "events.db")})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyMigrations(Migrations()); err != nil {
		store.Close()
		t.Fatal(err)
	}
	options = append(options, WithoutDispatcher())
	bus, err := New(store, slog.New(slog.NewTextHandler(io.Discard, nil)), options...)
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		bus.Close()
		_ = store.Close()
	})
	return bus, store
}

func scoped(workspace string) context.Context {
	return workspacectx.With(context.Background(), workspace)
}

func TestWebhookPersistenceFilteringSigningAndIsolation(t *testing.T) {
	t.Setenv("NIMBUS_TEST_WEBHOOK_SECRET", "correct horse battery staple")
	var mu sync.Mutex
	var body []byte
	var signature string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		body, _ = io.ReadAll(request.Body)
		signature = request.Header.Get("X-Nimbus-Signature")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()

	bus, store := testBus(t)
	alpha := scoped("alpha")
	webhook, err := bus.CreateWebhook(alpha, WebhookInput{
		Name: "mutations", URL: target.URL, SecretEnv: "NIMBUS_TEST_WEBHOOK_SECRET",
		EventTypes: []string{"provider.mutation"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !webhook.SigningConfigured {
		t.Fatal("signing should be configured")
	}
	event, err := bus.Publish(alpha, Event{
		Type: "provider.mutation", Provider: "aws", Service: "s3",
		Method: "PUT", Path: "/bucket", Status: 200,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bus.Publish(alpha, Event{Type: "server.ready"}); err != nil {
		t.Fatal(err)
	}
	if err := bus.DispatchOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	mac := hmac.New(sha256.New, []byte("correct horse battery staple"))
	_, _ = mac.Write(body)
	wantSignature := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if signature != wantSignature {
		mu.Unlock()
		t.Fatalf("signature = %q, want %q", signature, wantSignature)
	}
	mu.Unlock()
	deliveries, err := bus.ListDeliveries(alpha, 100)
	if err != nil || len(deliveries) != 1 || deliveries[0].Status != "delivered" {
		t.Fatalf("deliveries = %#v, err=%v", deliveries, err)
	}
	events, _ := bus.ListEvents(alpha, "", "", "", 100)
	if len(events) != 2 || events[1].ID != event.ID {
		t.Fatalf("alpha events = %#v", events)
	}
	other, _ := bus.ListEvents(scoped("beta"), "", "", "", 100)
	if len(other) != 0 {
		t.Fatalf("cross-workspace events = %#v", other)
	}

	bus.Close()
	restarted, err := New(store, nil, WithoutDispatcher())
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	persisted, err := restarted.ListWebhooks(alpha)
	if err != nil || len(persisted) != 1 || persisted[0].ID != webhook.ID {
		t.Fatalf("persisted webhooks = %#v, err=%v", persisted, err)
	}
}

func TestWebhookRetryAndExplicitRedelivery(t *testing.T) {
	var mu sync.Mutex
	fail := true
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer target.Close()
	bus, _ := testBus(t)
	ctx := scoped("retry")
	if _, err := bus.CreateWebhook(ctx, WebhookInput{Name: "retry", URL: target.URL}); err != nil {
		t.Fatal(err)
	}
	if _, err := bus.Publish(ctx, Event{Type: "provider.mutation"}); err != nil {
		t.Fatal(err)
	}
	if err := bus.DispatchOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	deliveries, _ := bus.ListDeliveries(ctx, 10)
	if len(deliveries) != 1 || deliveries[0].Status != "retrying" || deliveries[0].Attempts != 1 {
		t.Fatalf("failed delivery = %#v", deliveries)
	}
	mu.Lock()
	fail = false
	mu.Unlock()
	if err := bus.Redeliver(ctx, deliveries[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := bus.DispatchOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	deliveries, _ = bus.ListDeliveries(ctx, 10)
	if deliveries[0].Status != "delivered" || deliveries[0].ResponseStatus != http.StatusAccepted {
		t.Fatalf("redelivered = %#v", deliveries[0])
	}
}

func TestMutationInterceptorRecordsCompletedStatus(t *testing.T) {
	bus, _ := testBus(t)
	handler := bus.Interceptor()("aws", "sqs", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	request := httptest.NewRequest(http.MethodPost, "/queue", nil)
	request = request.WithContext(scoped("team-a"))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	events, err := bus.ListEvents(scoped("team-a"), "provider.mutation", "aws", "sqs", 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %#v, err=%v", events, err)
	}
	if events[0].Status != http.StatusCreated || events[0].Method != http.MethodPost {
		t.Fatalf("event = %#v", events[0])
	}
}

func TestWebhookValidation(t *testing.T) {
	bus, _ := testBus(t)
	for _, input := range []WebhookInput{
		{Name: "../bad", URL: "https://example.test"},
		{Name: "bad-url", URL: "file:///tmp/hook"},
		{Name: "credentials", URL: "https://user:secret@example.test/hook"},
		{Name: "bad-event", URL: "https://example.test", EventTypes: []string{"Bad Event"}},
	} {
		if _, err := bus.CreateWebhook(context.Background(), input); err == nil {
			t.Fatalf("invalid webhook accepted: %#v", input)
		}
	}
}
