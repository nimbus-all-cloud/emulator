package events

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const (
	maxEventData        = 256 << 10
	maxDeliveryError    = 1024
	maxDeliveryAttempts = 5
)

type Option func(*Bus)

func WithHTTPClient(client *http.Client) Option {
	return func(bus *Bus) {
		if client != nil {
			bus.client = client
		}
	}
}

func WithPollInterval(interval time.Duration) Option {
	return func(bus *Bus) { bus.pollInterval = interval }
}

func WithoutDispatcher() Option {
	return func(bus *Bus) { bus.pollInterval = 0 }
}

// Bus stores events and delivers its durable webhook outbox.
type Bus struct {
	store        *db.Store
	logger       *slog.Logger
	client       *http.Client
	pollInterval time.Duration
	autoStart    bool
	ctx          context.Context
	cancel       context.CancelFunc
	wg           sync.WaitGroup
	startOnce    sync.Once
}

func New(store *db.Store, logger *slog.Logger, options ...Option) (*Bus, error) {
	if store == nil {
		return nil, errors.New("events store is required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	bus := &Bus{
		store: store, logger: logger,
		client: &http.Client{Timeout: 5 * time.Second}, pollInterval: time.Second,
		autoStart: true,
	}
	for _, option := range options {
		option(bus)
	}
	bus.ctx, bus.cancel = context.WithCancel(context.Background())
	if bus.autoStart {
		bus.Start()
	}
	return bus, nil
}

// WithoutAutoStart lets application composition register the interceptor
// before starting background delivery. Call Start after composition succeeds.
func WithoutAutoStart() Option {
	return func(bus *Bus) { bus.autoStart = false }
}

// Start begins the dispatcher once. It is a no-op when polling is disabled.
func (b *Bus) Start() {
	if b == nil || b.pollInterval <= 0 {
		return
	}
	b.startOnce.Do(func() {
		b.wg.Add(1)
		go b.dispatchLoop()
	})
}

func (b *Bus) Close() {
	if b == nil || b.cancel == nil {
		return
	}
	b.cancel()
	b.wg.Wait()
}

func newID(prefix string) string {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return prefix + fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return prefix + hex.EncodeToString(raw)
}

func nowString() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func mutation(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (writer *statusWriter) WriteHeader(status int) {
	if writer.status == 0 {
		writer.status = status
	}
	writer.ResponseWriter.WriteHeader(status)
}

func (writer *statusWriter) Write(body []byte) (int, error) {
	if writer.status == 0 {
		writer.status = http.StatusOK
	}
	return writer.ResponseWriter.Write(body)
}

func (writer *statusWriter) Unwrap() http.ResponseWriter { return writer.ResponseWriter }

// Interceptor records each completed mutating provider/plugin request.
func (b *Bus) Interceptor() gateway.Interceptor {
	return func(provider, service string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
			if !mutation(request.Method) {
				next.ServeHTTP(w, request)
				return
			}
			writer := &statusWriter{ResponseWriter: w}
			next.ServeHTTP(writer, request)
			status := writer.status
			if status == 0 {
				status = http.StatusOK
			}
			_, err := b.Publish(request.Context(), Event{
				Type: "provider.mutation", Provider: provider, Service: service,
				Method: request.Method, Path: request.URL.Path, Status: status,
				Data: eventData(map[string]any{"query_present": request.URL.RawQuery != ""}),
			})
			if err != nil {
				b.logger.Warn("nimbus: persist provider event", "provider", provider, "service", service, "err", err)
			}
		})
	}
}

// Publish writes an event and creates matching delivery rows atomically.
func (b *Bus) Publish(ctx context.Context, event Event) (Event, error) {
	if event.ID == "" {
		event.ID = newID("evt_")
	}
	if event.Type == "" || len(event.Type) > 128 || strings.ContainsAny(event.Type, "\r\n") {
		return Event{}, errors.New("event type is invalid")
	}
	if event.Workspace == "" {
		event.Workspace = workspacectx.From(ctx)
	}
	if event.At.IsZero() {
		event.At = time.Now().UTC()
	}
	if len(event.Data) == 0 {
		event.Data = json.RawMessage(`{}`)
	}
	if len(event.Data) > maxEventData || !json.Valid(event.Data) {
		return Event{}, errors.New("event data must be valid JSON within 256 KiB")
	}
	tx, err := b.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return Event{}, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, b.store.Rebind(`INSERT INTO ext_events
		(workspace,id,type,provider,service,method,path,status,data,created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)`), event.Workspace, event.ID, event.Type,
		event.Provider, event.Service, event.Method, event.Path, event.Status,
		string(event.Data), event.At.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return Event{}, err
	}
	rows, err := tx.QueryContext(ctx, b.store.Rebind(`SELECT id,event_types FROM ext_webhooks
		WHERE workspace=? AND enabled=1`), event.Workspace)
	if err != nil {
		return Event{}, err
	}
	type target struct{ id, types string }
	targets := []target{}
	for rows.Next() {
		var item target
		if err := rows.Scan(&item.id, &item.types); err != nil {
			rows.Close()
			return Event{}, err
		}
		targets = append(targets, item)
	}
	if err := rows.Close(); err != nil {
		return Event{}, err
	}
	now := nowString()
	for _, target := range targets {
		if !matchesEventTypes(target.types, event.Type) {
			continue
		}
		_, err = tx.ExecContext(ctx, b.store.Rebind(`INSERT INTO ext_webhook_deliveries
			(workspace,id,event_id,webhook_id,status,attempts,next_attempt_at,lease_until,
			 response_status,last_error,created_at,delivered_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`), event.Workspace, newID("delivery_"),
			event.ID, target.id, "pending", 0, now, "", 0, "", now, "")
		if err != nil {
			return Event{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Event{}, err
	}
	return event, nil
}

func matchesEventTypes(raw, eventType string) bool {
	var types []string
	if json.Unmarshal([]byte(raw), &types) != nil {
		return false
	}
	for _, candidate := range types {
		if candidate == "*" || candidate == eventType {
			return true
		}
	}
	return false
}

func (b *Bus) dispatchLoop() {
	defer b.wg.Done()
	ticker := time.NewTicker(b.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-b.ctx.Done():
			return
		case <-ticker.C:
			if err := b.DispatchOnce(b.ctx); err != nil && !errors.Is(err, context.Canceled) {
				b.logger.Warn("nimbus: dispatch webhooks", "err", err)
			}
		}
	}
}

// DispatchOnce claims and delivers up to 32 ready outbox entries.
func (b *Bus) DispatchOnce(ctx context.Context) error {
	now := nowString()
	rows, err := b.store.DB().QueryContext(ctx, b.store.Rebind(`SELECT workspace,id
		FROM ext_webhook_deliveries
		WHERE status IN ('pending','retrying','delivering') AND next_attempt_at<=?
		  AND (lease_until='' OR lease_until<=?)
		ORDER BY next_attempt_at,id LIMIT 32`), now, now)
	if err != nil {
		return err
	}
	type candidate struct{ workspace, id string }
	items := []candidate{}
	for rows.Next() {
		var item candidate
		if err := rows.Scan(&item.workspace, &item.id); err != nil {
			rows.Close()
			return err
		}
		items = append(items, item)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, item := range items {
		if err := b.deliver(ctx, item.workspace, item.id); err != nil {
			b.logger.Warn("nimbus: webhook delivery", "delivery", item.id, "err", err)
		}
	}
	return nil
}

func (b *Bus) deliver(ctx context.Context, workspace, id string) error {
	leaseUntil := time.Now().UTC().Add(30 * time.Second).Format(time.RFC3339Nano)
	result, err := b.store.DB().ExecContext(ctx, b.store.Rebind(`UPDATE ext_webhook_deliveries
		SET status='delivering',lease_until=? WHERE workspace=? AND id=?
		AND status IN ('pending','retrying','delivering') AND (lease_until='' OR lease_until<=?)`),
		leaseUntil, workspace, id, nowString())
	if err != nil {
		return err
	}
	changed, _ := result.RowsAffected()
	if changed == 0 {
		return nil
	}
	var targetURL, secretEnv string
	var attempts int
	err = b.store.DB().QueryRowContext(ctx, b.store.Rebind(`SELECT
		w.url,w.secret_env,d.attempts
		FROM ext_webhook_deliveries d
		JOIN ext_events e ON e.workspace=d.workspace AND e.id=d.event_id
		JOIN ext_webhooks w ON w.workspace=d.workspace AND w.id=d.webhook_id
		WHERE d.workspace=? AND d.id=? AND w.enabled=1`), workspace, id).
		Scan(&targetURL, &secretEnv, &attempts)
	if err != nil {
		return b.finishFailure(ctx, workspace, id, attempts, 0, "webhook or event unavailable")
	}
	event, err := b.eventForDelivery(ctx, workspace, id)
	if err != nil {
		return b.finishFailure(ctx, workspace, id, attempts, 0, "event unavailable")
	}
	payload, _ := json.Marshal(event)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		return b.finishFailure(ctx, workspace, id, attempts, 0, "invalid webhook URL")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "Nimbus-Webhooks/1.0")
	request.Header.Set("X-Nimbus-Event", event.Type)
	request.Header.Set("X-Nimbus-Delivery", id)
	if secretEnv != "" {
		secret := os.Getenv(secretEnv)
		if secret == "" {
			return b.finishFailure(ctx, workspace, id, attempts, 0, "signing secret is unavailable")
		}
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write(payload)
		request.Header.Set("X-Nimbus-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	response, err := b.client.Do(request)
	if err != nil {
		return b.finishFailure(ctx, workspace, id, attempts, 0, "delivery request failed")
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	_ = response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return b.finishFailure(ctx, workspace, id, attempts, response.StatusCode, "webhook returned non-success status")
	}
	_, err = b.store.DB().ExecContext(ctx, b.store.Rebind(`UPDATE ext_webhook_deliveries
		SET status='delivered',attempts=?,lease_until='',response_status=?,
		    last_error='',delivered_at=? WHERE workspace=? AND id=?`),
		attempts+1, response.StatusCode, nowString(), workspace, id)
	return err
}

func (b *Bus) eventForDelivery(ctx context.Context, workspace, deliveryID string) (Event, error) {
	var event Event
	var data, created string
	err := b.store.DB().QueryRowContext(ctx, b.store.Rebind(`SELECT e.id,e.type,e.workspace,
		e.provider,e.service,e.method,e.path,e.status,e.data,e.created_at
		FROM ext_webhook_deliveries d JOIN ext_events e
		  ON e.workspace=d.workspace AND e.id=d.event_id
		WHERE d.workspace=? AND d.id=?`), workspace, deliveryID).
		Scan(&event.ID, &event.Type, &event.Workspace, &event.Provider, &event.Service,
			&event.Method, &event.Path, &event.Status, &data, &created)
	if err == nil {
		event.Data = json.RawMessage(data)
		event.At = eventTime(created)
	}
	return event, err
}

func (b *Bus) finishFailure(ctx context.Context, workspace, id string, attempts, status int, message string) error {
	attempts++
	state := "retrying"
	next := time.Now().UTC().Add(time.Duration(1<<min(attempts-1, 4)) * time.Second)
	if attempts >= maxDeliveryAttempts {
		state = "failed"
		next = time.Now().UTC()
	}
	if len(message) > maxDeliveryError {
		message = message[:maxDeliveryError]
	}
	_, err := b.store.DB().ExecContext(ctx, b.store.Rebind(`UPDATE ext_webhook_deliveries
		SET status=?,attempts=?,next_attempt_at=?,lease_until='',response_status=?,
		    last_error=? WHERE workspace=? AND id=?`), state, attempts,
		next.Format(time.RFC3339Nano), status, message, workspace, id)
	return err
}
