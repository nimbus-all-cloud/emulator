package events

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

var (
	webhookNamePattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$")
	secretEnvPattern   = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,127}$")
	eventTypePattern   = regexp.MustCompile("^(\\*|[a-z][a-z0-9_.-]{0,127})$")
)

// RegisterRoutes mounts the workspace-scoped event and webhook API.
func RegisterRoutes(mux *http.ServeMux, bus *Bus) {
	mux.HandleFunc("GET /api/v1/events", bus.handleListEvents)
	mux.HandleFunc("GET /api/v1/events/{id}", bus.handleGetEvent)
	mux.HandleFunc("GET /api/v1/webhooks", bus.handleListWebhooks)
	mux.HandleFunc("POST /api/v1/webhooks", bus.handleCreateWebhook)
	mux.HandleFunc("GET /api/v1/webhooks/{id}", bus.handleGetWebhook)
	mux.HandleFunc("PATCH /api/v1/webhooks/{id}", bus.handlePatchWebhook)
	mux.HandleFunc("DELETE /api/v1/webhooks/{id}", bus.handleDeleteWebhook)
	mux.HandleFunc("GET /api/v1/webhook-deliveries", bus.handleListDeliveries)
	mux.HandleFunc("POST /api/v1/webhook-deliveries/{id}/redeliver", bus.handleRedeliver)
}

func decodeJSON(w http.ResponseWriter, request *http.Request, output any) error {
	defer request.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, request.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("expected one JSON object")
		}
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func requestLimit(request *http.Request) int {
	limit, _ := strconv.Atoi(request.URL.Query().Get("limit"))
	if limit < 1 || limit > 500 {
		return 100
	}
	return limit
}

func validateWebhookInput(input *WebhookInput) error {
	input.Name = strings.TrimSpace(input.Name)
	input.URL = strings.TrimSpace(input.URL)
	input.SecretEnv = strings.TrimSpace(input.SecretEnv)
	if !webhookNamePattern.MatchString(input.Name) {
		return errors.New("name must contain 1-64 letters, numbers, dots, dashes, or underscores")
	}
	parsed, err := url.Parse(input.URL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" || len(input.URL) > 2048 {
		return errors.New("url must be an HTTP(S) URL without credentials or a fragment")
	}
	if input.SecretEnv != "" && !secretEnvPattern.MatchString(input.SecretEnv) {
		return errors.New("secret_env must be a valid environment variable name")
	}
	if len(input.EventTypes) == 0 {
		input.EventTypes = []string{"*"}
	}
	seen := map[string]bool{}
	for index, eventType := range input.EventTypes {
		eventType = strings.ToLower(strings.TrimSpace(eventType))
		if !eventTypePattern.MatchString(eventType) {
			return fmt.Errorf("invalid event type %q", eventType)
		}
		if seen[eventType] {
			return fmt.Errorf("duplicate event type %q", eventType)
		}
		seen[eventType] = true
		input.EventTypes[index] = eventType
	}
	return nil
}

func scanWebhook(scanner interface{ Scan(...any) error }) (Webhook, error) {
	var webhook Webhook
	var raw string
	var enabled int
	err := scanner.Scan(&webhook.ID, &webhook.Workspace, &webhook.Name, &webhook.URL,
		&webhook.secretEnv, &raw, &enabled, &webhook.CreatedAt, &webhook.UpdatedAt)
	if err == nil {
		_ = json.Unmarshal([]byte(raw), &webhook.EventTypes)
		if webhook.EventTypes == nil {
			webhook.EventTypes = []string{}
		}
		webhook.Enabled = enabled != 0
		webhook.SigningConfigured = webhook.secretEnv != "" && os.Getenv(webhook.secretEnv) != ""
	}
	return webhook, err
}

const webhookColumns = `id,workspace,name,url,secret_env,event_types,enabled,created_at,updated_at`

func (b *Bus) CreateWebhook(ctx context.Context, input WebhookInput) (Webhook, error) {
	if err := validateWebhookInput(&input); err != nil {
		return Webhook{}, err
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	webhook := Webhook{
		ID: newID("webhook_"), Workspace: workspacectx.From(ctx), Name: input.Name,
		URL: input.URL, EventTypes: input.EventTypes, Enabled: enabled,
		SigningConfigured: input.SecretEnv != "" && os.Getenv(input.SecretEnv) != "",
		CreatedAt:         nowString(), UpdatedAt: nowString(), secretEnv: input.SecretEnv,
	}
	raw, _ := json.Marshal(webhook.EventTypes)
	_, err := b.store.DB().ExecContext(ctx, b.store.Rebind("INSERT INTO ext_webhooks "+
		"(workspace,id,name,url,secret_env,event_types,enabled,created_at,updated_at) "+
		"VALUES (?,?,?,?,?,?,?,?,?)"), webhook.Workspace, webhook.ID, webhook.Name,
		webhook.URL, webhook.secretEnv, string(raw), boolInt(webhook.Enabled),
		webhook.CreatedAt, webhook.UpdatedAt)
	return webhook, err
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func (b *Bus) GetWebhook(ctx context.Context, id string) (Webhook, error) {
	return scanWebhook(b.store.DB().QueryRowContext(ctx, b.store.Rebind(
		"SELECT "+webhookColumns+" FROM ext_webhooks WHERE workspace=? AND id=?"),
		workspacectx.From(ctx), id))
}

func (b *Bus) ListWebhooks(ctx context.Context) ([]Webhook, error) {
	rows, err := b.store.DB().QueryContext(ctx, b.store.Rebind(
		`SELECT `+webhookColumns+` FROM ext_webhooks WHERE workspace=? ORDER BY name,id`),
		workspacectx.From(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	output := []Webhook{}
	for rows.Next() {
		webhook, err := scanWebhook(rows)
		if err != nil {
			return nil, err
		}
		output = append(output, webhook)
	}
	return output, rows.Err()
}

func (b *Bus) PatchWebhook(ctx context.Context, id string, patch WebhookPatch) (Webhook, error) {
	current, err := b.GetWebhook(ctx, id)
	if err != nil {
		return Webhook{}, err
	}
	input := WebhookInput{
		Name: current.Name, URL: current.URL, SecretEnv: current.secretEnv,
		EventTypes: current.EventTypes, Enabled: &current.Enabled,
	}
	if patch.Name != nil {
		input.Name = *patch.Name
	}
	if patch.URL != nil {
		input.URL = *patch.URL
	}
	if patch.SecretEnv != nil {
		input.SecretEnv = *patch.SecretEnv
	}
	if patch.EventTypes != nil {
		input.EventTypes = *patch.EventTypes
	}
	if patch.Enabled != nil {
		input.Enabled = patch.Enabled
	}
	if err := validateWebhookInput(&input); err != nil {
		return Webhook{}, err
	}
	current.Name, current.URL, current.secretEnv = input.Name, input.URL, input.SecretEnv
	current.EventTypes, current.Enabled = input.EventTypes, *input.Enabled
	current.UpdatedAt = nowString()
	current.SigningConfigured = current.secretEnv != "" && os.Getenv(current.secretEnv) != ""
	raw, _ := json.Marshal(current.EventTypes)
	_, err = b.store.DB().ExecContext(ctx, b.store.Rebind(`UPDATE ext_webhooks
		SET name=?,url=?,secret_env=?,event_types=?,enabled=?,updated_at=?
		WHERE workspace=? AND id=?`), current.Name, current.URL, current.secretEnv,
		string(raw), boolInt(current.Enabled), current.UpdatedAt, current.Workspace, current.ID)
	return current, err
}

func (b *Bus) DeleteWebhook(ctx context.Context, id string) (bool, error) {
	workspace := workspacectx.From(ctx)
	tx, err := b.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, b.store.Rebind(`DELETE FROM ext_webhook_deliveries
		WHERE workspace=? AND webhook_id=?`), workspace, id); err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, b.store.Rebind(`DELETE FROM ext_webhooks
		WHERE workspace=? AND id=?`), workspace, id)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	changed, _ := result.RowsAffected()
	return changed > 0, nil
}

func scanEvent(scanner interface{ Scan(...any) error }) (Event, error) {
	var event Event
	var raw, created string
	err := scanner.Scan(&event.ID, &event.Type, &event.Workspace, &event.Provider,
		&event.Service, &event.Method, &event.Path, &event.Status, &raw, &created)
	if err == nil {
		event.Data = json.RawMessage(raw)
		event.At = eventTime(created)
	}
	return event, err
}

func (b *Bus) ListEvents(ctx context.Context, eventType, provider, service string, limit int) ([]Event, error) {
	query := `SELECT id,type,workspace,provider,service,method,path,status,data,created_at
		FROM ext_events WHERE workspace=?`
	args := []any{workspacectx.From(ctx)}
	for _, filter := range []struct{ column, value string }{
		{"type", eventType}, {"provider", provider}, {"service", service},
	} {
		if filter.value != "" {
			query += " AND " + filter.column + "=?"
			args = append(args, filter.value)
		}
	}
	query += " ORDER BY created_at DESC,id LIMIT ?"
	args = append(args, limit)
	rows, err := b.store.DB().QueryContext(ctx, b.store.Rebind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	output := []Event{}
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		output = append(output, event)
	}
	return output, rows.Err()
}

func (b *Bus) GetEvent(ctx context.Context, id string) (Event, error) {
	return scanEvent(b.store.DB().QueryRowContext(ctx, b.store.Rebind(`SELECT
		id,type,workspace,provider,service,method,path,status,data,created_at
		FROM ext_events WHERE workspace=? AND id=?`), workspacectx.From(ctx), id))
}

func scanDelivery(scanner interface{ Scan(...any) error }) (Delivery, error) {
	var delivery Delivery
	return delivery, scanner.Scan(&delivery.ID, &delivery.Workspace, &delivery.EventID,
		&delivery.WebhookID, &delivery.Status, &delivery.Attempts, &delivery.NextAttemptAt,
		&delivery.ResponseStatus, &delivery.LastError, &delivery.CreatedAt, &delivery.DeliveredAt)
}

func (b *Bus) ListDeliveries(ctx context.Context, limit int) ([]Delivery, error) {
	rows, err := b.store.DB().QueryContext(ctx, b.store.Rebind(`SELECT id,workspace,event_id,
		webhook_id,status,attempts,next_attempt_at,response_status,last_error,created_at,delivered_at
		FROM ext_webhook_deliveries WHERE workspace=? ORDER BY created_at DESC,id LIMIT ?`),
		workspacectx.From(ctx), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	output := []Delivery{}
	for rows.Next() {
		delivery, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}
		output = append(output, delivery)
	}
	return output, rows.Err()
}

func (b *Bus) Redeliver(ctx context.Context, id string) error {
	result, err := b.store.DB().ExecContext(ctx, b.store.Rebind(`UPDATE ext_webhook_deliveries
		SET status='pending',attempts=0,next_attempt_at=?,lease_until='',response_status=0,
		    last_error='',delivered_at='' WHERE workspace=? AND id=?`),
		nowString(), workspacectx.From(ctx), id)
	if err != nil {
		return err
	}
	changed, _ := result.RowsAffected()
	if changed == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (b *Bus) handleListEvents(w http.ResponseWriter, request *http.Request) {
	items, err := b.ListEvents(request.Context(), request.URL.Query().Get("type"),
		request.URL.Query().Get("provider"), request.URL.Query().Get("service"), requestLimit(request))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list events failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": items})
}

func (b *Bus) handleGetEvent(w http.ResponseWriter, request *http.Request) {
	event, err := b.GetEvent(request.Context(), request.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "event not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "get event failed")
		return
	}
	writeJSON(w, http.StatusOK, event)
}

func (b *Bus) handleListWebhooks(w http.ResponseWriter, request *http.Request) {
	items, err := b.ListWebhooks(request.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list webhooks failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"webhooks": items})
}

func (b *Bus) handleCreateWebhook(w http.ResponseWriter, request *http.Request) {
	var input WebhookInput
	if err := decodeJSON(w, request, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	webhook, err := b.CreateWebhook(request.Context(), input)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, webhook)
}

func (b *Bus) handleGetWebhook(w http.ResponseWriter, request *http.Request) {
	webhook, err := b.GetWebhook(request.Context(), request.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "webhook not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "get webhook failed")
		return
	}
	writeJSON(w, http.StatusOK, webhook)
}

func (b *Bus) handlePatchWebhook(w http.ResponseWriter, request *http.Request) {
	var patch WebhookPatch
	if err := decodeJSON(w, request, &patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	webhook, err := b.PatchWebhook(request.Context(), request.PathValue("id"), patch)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "webhook not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, webhook)
}

func (b *Bus) handleDeleteWebhook(w http.ResponseWriter, request *http.Request) {
	deleted, err := b.DeleteWebhook(request.Context(), request.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "delete webhook failed")
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, "webhook not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (b *Bus) handleListDeliveries(w http.ResponseWriter, request *http.Request) {
	items, err := b.ListDeliveries(request.Context(), requestLimit(request))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list deliveries failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deliveries": items})
}

func (b *Bus) handleRedeliver(w http.ResponseWriter, request *http.Request) {
	if err := b.Redeliver(request.Context(), request.PathValue("id")); errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "delivery not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "redelivery failed")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "pending"})
}
