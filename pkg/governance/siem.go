package governance

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type SIEMSink struct {
	ID                      string `json:"id"`
	Workspace               string `json:"workspace"`
	Name                    string `json:"name"`
	URL                     string `json:"url"`
	Format                  string `json:"format"`
	Enabled                 bool   `json:"enabled"`
	BatchSize               int    `json:"batch_size"`
	CursorID                int64  `json:"cursor_id"`
	Attempts                int    `json:"attempts"`
	NextAttemptAt           string `json:"next_attempt_at,omitempty"`
	LastError               string `json:"last_error,omitempty"`
	SecretConfigured        bool   `json:"secret_configured"`
	AuthorizationConfigured bool   `json:"authorization_configured"`
	CreatedAt               string `json:"created_at"`
	UpdatedAt               string `json:"updated_at"`
}

type siemSinkRecord struct {
	SIEMSink
	secret, authorization, leaseOwner, leaseUntil string
}

type SIEMSinkInput struct {
	Name          string `json:"name"`
	URL           string `json:"url"`
	Format        string `json:"format"`
	Secret        string `json:"secret"`
	Authorization string `json:"authorization"`
	Enabled       *bool  `json:"enabled"`
	BatchSize     int    `json:"batch_size"`
}

type SIEMDelivery struct {
	ID           int64  `json:"id"`
	SinkID       string `json:"sink_id"`
	Workspace    string `json:"workspace"`
	FirstAuditID int64  `json:"first_audit_id"`
	LastAuditID  int64  `json:"last_audit_id"`
	EventCount   int    `json:"event_count"`
	Status       string `json:"status"`
	HTTPStatus   int    `json:"http_status"`
	Error        string `json:"error,omitempty"`
	AttemptedAt  string `json:"attempted_at"`
}

func allowInsecureSIEM() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("NIMBUS_SIEM_ALLOW_HTTP"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func validateSinkInput(input *SIEMSinkInput) error {
	input.Name = trimmed(input.Name, 128)
	input.URL = strings.TrimSpace(input.URL)
	input.Format = strings.ToLower(strings.TrimSpace(input.Format))
	input.Secret = trimmed(input.Secret, 4096)
	input.Authorization = trimmed(input.Authorization, 4096)
	if input.Name == "" {
		return fmt.Errorf("name is required")
	}
	parsed, err := url.Parse(input.URL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return fmt.Errorf("url must be an absolute http or https URL")
	}
	host := parsed.Hostname()
	ip := net.ParseIP(host)
	loopback := strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
	if parsed.Scheme != "https" && !loopback && !allowInsecureSIEM() {
		return fmt.Errorf("SIEM URLs require HTTPS (set NIMBUS_SIEM_ALLOW_HTTP=1 only for trusted test networks)")
	}
	if input.Format == "" {
		input.Format = "json"
	}
	if input.Format != "json" && input.Format != "jsonl" && input.Format != "cef" {
		return fmt.Errorf("format must be json, jsonl, or cef")
	}
	if input.BatchSize == 0 {
		input.BatchSize = 100
	}
	if input.BatchSize < 1 || input.BatchSize > 1000 {
		return fmt.Errorf("batch_size must be between 1 and 1000")
	}
	return nil
}

func scanSink(scanner interface{ Scan(...any) error }) (siemSinkRecord, error) {
	var sink siemSinkRecord
	var enabled int
	err := scanner.Scan(&sink.ID, &sink.Workspace, &sink.Name, &sink.URL, &sink.Format,
		&sink.secret, &sink.authorization, &enabled, &sink.BatchSize, &sink.CursorID,
		&sink.Attempts, &sink.NextAttemptAt, &sink.LastError, &sink.leaseOwner, &sink.leaseUntil,
		&sink.CreatedAt, &sink.UpdatedAt)
	sink.Enabled = enabled != 0
	sink.SecretConfigured = sink.secret != ""
	sink.AuthorizationConfigured = sink.authorization != ""
	return sink, err
}

const sinkColumns = `id,workspace,name,url,format,secret,authorization_header,enabled,batch_size,cursor_id,
	attempts,next_attempt_at,last_error,lease_owner,lease_until,created_at,updated_at`

func (e *Engine) CreateSIEMSink(ctx context.Context, input SIEMSinkInput) (SIEMSink, error) {
	if err := validateSinkInput(&input); err != nil {
		return SIEMSink{}, err
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	record := siemSinkRecord{SIEMSink: SIEMSink{
		ID: randomID("siem_"), Workspace: workspacectx.From(ctx), Name: input.Name, URL: input.URL,
		Format: input.Format, Enabled: enabled, BatchSize: input.BatchSize, CreatedAt: now, UpdatedAt: now,
	}, secret: input.Secret, authorization: input.Authorization}
	_, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`INSERT INTO governance_siem_sinks
		(id,workspace,name,url,format,secret,authorization_header,enabled,batch_size,cursor_id,attempts,next_attempt_at,
		last_error,lease_owner,lease_until,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,0,0,'','','','',?,?)`),
		record.ID, record.Workspace, record.Name, record.URL, record.Format, record.secret,
		record.authorization, boolInt(record.Enabled), record.BatchSize, record.CreatedAt, record.UpdatedAt)
	if err != nil {
		return SIEMSink{}, err
	}
	record.SecretConfigured = record.secret != ""
	record.AuthorizationConfigured = record.authorization != ""
	return record.SIEMSink, nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func (e *Engine) ListSIEMSinks(ctx context.Context) ([]SIEMSink, error) {
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT `+sinkColumns+`
		FROM governance_siem_sinks WHERE workspace=? ORDER BY name,id`), workspacectx.From(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []SIEMSink{}
	for rows.Next() {
		record, err := scanSink(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, record.SIEMSink)
	}
	return result, rows.Err()
}

func (e *Engine) getSink(ctx context.Context, workspace, id string) (siemSinkRecord, error) {
	return scanSink(e.store.DB().QueryRowContext(ctx, e.store.Rebind(`SELECT `+sinkColumns+`
		FROM governance_siem_sinks WHERE workspace=? AND id=?`), workspace, id))
}

func (e *Engine) UpdateSIEMSink(ctx context.Context, id string, input SIEMSinkInput) (SIEMSink, error) {
	workspace := workspacectx.From(ctx)
	existing, err := e.getSink(ctx, workspace, id)
	if err != nil {
		return SIEMSink{}, err
	}
	if input.Name == "" {
		input.Name = existing.Name
	}
	if input.URL == "" {
		input.URL = existing.URL
	}
	if input.Format == "" {
		input.Format = existing.Format
	}
	if input.BatchSize == 0 {
		input.BatchSize = existing.BatchSize
	}
	if input.Secret == "" {
		input.Secret = existing.secret
	}
	if input.Authorization == "" {
		input.Authorization = existing.authorization
	}
	if err := validateSinkInput(&input); err != nil {
		return SIEMSink{}, err
	}
	enabled := existing.Enabled
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = e.store.DB().ExecContext(ctx, e.store.Rebind(`UPDATE governance_siem_sinks SET
		name=?,url=?,format=?,secret=?,authorization_header=?,enabled=?,batch_size=?,attempts=0,next_attempt_at='',last_error='',
		lease_owner='',lease_until='',updated_at=? WHERE workspace=? AND id=?`), input.Name, input.URL, input.Format,
		input.Secret, input.Authorization, boolInt(enabled), input.BatchSize, now, workspace, id)
	if err != nil {
		return SIEMSink{}, err
	}
	updated, err := e.getSink(ctx, workspace, id)
	return updated.SIEMSink, err
}

func (e *Engine) DeleteSIEMSink(ctx context.Context, id string) (bool, error) {
	workspace := workspacectx.From(ctx)
	tx, err := e.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, e.store.Rebind(`DELETE FROM governance_siem_deliveries WHERE workspace=? AND sink_id=?`), workspace, id); err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, e.store.Rebind(`DELETE FROM governance_siem_sinks WHERE workspace=? AND id=?`), workspace, id)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	changed, _ := result.RowsAffected()
	return changed > 0, nil
}

func (e *Engine) ListSIEMDeliveries(ctx context.Context, id string, limit int) ([]SIEMDelivery, error) {
	if limit < 1 || limit > 500 {
		limit = 100
	}
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT id,sink_id,workspace,first_audit_id,last_audit_id,
		event_count,status,http_status,error,attempted_at FROM governance_siem_deliveries
		WHERE workspace=? AND sink_id=? ORDER BY id DESC LIMIT ?`), workspacectx.From(ctx), id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []SIEMDelivery{}
	for rows.Next() {
		var delivery SIEMDelivery
		if err := rows.Scan(&delivery.ID, &delivery.SinkID, &delivery.Workspace, &delivery.FirstAuditID,
			&delivery.LastAuditID, &delivery.EventCount, &delivery.Status, &delivery.HTTPStatus,
			&delivery.Error, &delivery.AttemptedAt); err != nil {
			return nil, err
		}
		result = append(result, delivery)
	}
	return result, rows.Err()
}

func (e *Engine) readySinks(ctx context.Context) ([]siemSinkRecord, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT `+sinkColumns+` FROM governance_siem_sinks
		WHERE enabled=1 AND (next_attempt_at='' OR next_attempt_at<=?) AND (lease_until='' OR lease_until<?)
		ORDER BY updated_at,id LIMIT 20`), now, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []siemSinkRecord{}
	for rows.Next() {
		sink, err := scanSink(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, sink)
	}
	return result, rows.Err()
}

func (e *Engine) claimSink(ctx context.Context, sink siemSinkRecord) (siemSinkRecord, bool) {
	now := time.Now().UTC()
	result, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`UPDATE governance_siem_sinks
		SET lease_owner=?,lease_until=? WHERE id=? AND enabled=1 AND (next_attempt_at='' OR next_attempt_at<=?)
		AND (lease_until='' OR lease_until<?)`), e.nodeID, now.Add(30*time.Second).Format(time.RFC3339Nano),
		sink.ID, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		e.logger.Warn("governance: claim SIEM sink", "sink", sink.ID, "err", err)
		return siemSinkRecord{}, false
	}
	changed, _ := result.RowsAffected()
	if changed == 0 {
		return siemSinkRecord{}, false
	}
	claimed, err := e.getSink(ctx, sink.Workspace, sink.ID)
	if err != nil {
		return siemSinkRecord{}, false
	}
	return claimed, true
}

func (e *Engine) auditBatch(ctx context.Context, sink siemSinkRecord) ([]db.AuditEntry, error) {
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT id,workspace,session_id,request_id,ts,provider,
		service,action,principal,detail,status FROM audit_logs WHERE workspace=? AND id>? ORDER BY id LIMIT ?`),
		sink.Workspace, sink.CursorID, sink.BatchSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []db.AuditEntry{}
	for rows.Next() {
		var event db.AuditEntry
		if err := rows.Scan(&event.ID, &event.Workspace, &event.SessionID, &event.RequestID, &event.Ts,
			&event.Provider, &event.Service, &event.Action, &event.Principal, &event.Detail, &event.Status); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

func encodeSIEM(format string, events []db.AuditEntry) ([]byte, string, error) {
	switch format {
	case "json":
		body, err := json.Marshal(map[string]any{"source": "nimbus", "events": events})
		return body, "application/json", err
	case "jsonl":
		var body bytes.Buffer
		encoder := json.NewEncoder(&body)
		for _, event := range events {
			if err := encoder.Encode(event); err != nil {
				return nil, "", err
			}
		}
		return body.Bytes(), "application/x-ndjson", nil
	case "cef":
		var body strings.Builder
		for _, event := range events {
			severity := 3
			if event.Status >= 400 {
				severity = 7
			}
			fmt.Fprintf(&body, "CEF:0|Nimbus|Nimbus|1.0|%s|%s|%d|rt=%s suser=%s cs1=%s cs1Label=workspace cs2=%s cs2Label=service outcome=%d msg=%s\n",
				cefEscape(event.Action), cefEscape(event.Action), severity, cefExtension(event.Ts),
				cefExtension(event.Principal), cefExtension(event.Workspace), cefExtension(event.Provider+"/"+event.Service),
				event.Status, cefExtension(event.Detail))
		}
		return []byte(body.String()), "text/plain; charset=utf-8", nil
	default:
		return nil, "", fmt.Errorf("unsupported SIEM format %q", format)
	}
}

func cefEscape(value string) string {
	value = strings.ReplaceAll(value, "\\", "\\\\")
	value = strings.ReplaceAll(value, "|", "\\|")
	return strings.ReplaceAll(value, "\n", " ")
}

func cefExtension(value string) string {
	value = strings.ReplaceAll(value, "\\", "\\\\")
	value = strings.ReplaceAll(value, "=", "\\=")
	value = strings.ReplaceAll(value, "\n", " ")
	return strings.TrimSpace(value)
}

func (e *Engine) sendSink(ctx context.Context, sink siemSinkRecord, events []db.AuditEntry) (int, error) {
	body, contentType, err := encodeSIEM(sink.Format, events)
	if err != nil {
		return 0, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, sink.URL, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("User-Agent", "Nimbus-SIEM/1.0")
	request.Header.Set("X-Nimbus-Event-Count", strconv.Itoa(len(events)))
	if sink.authorization != "" {
		request.Header.Set("Authorization", sink.authorization)
	}
	if sink.secret != "" {
		mac := hmac.New(sha256.New, []byte(sink.secret))
		_, _ = mac.Write(body)
		request.Header.Set("X-Nimbus-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	response, err := e.httpClient.Do(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return response.StatusCode, fmt.Errorf("receiver returned HTTP %d", response.StatusCode)
	}
	return response.StatusCode, nil
}

func (e *Engine) completeDelivery(ctx context.Context, sink siemSinkRecord, events []db.AuditEntry, httpStatus int, sendErr error) {
	now := time.Now().UTC()
	firstID, lastID := int64(0), int64(0)
	if len(events) > 0 {
		firstID, lastID = events[0].ID, events[len(events)-1].ID
	}
	statusValue, errorValue := "delivered", ""
	if sendErr != nil {
		statusValue, errorValue = "failed", trimmed(sendErr.Error(), 2048)
	}
	_, _ = e.store.DB().ExecContext(ctx, e.store.Rebind(`INSERT INTO governance_siem_deliveries
		(sink_id,workspace,first_audit_id,last_audit_id,event_count,status,http_status,error,attempted_at)
		VALUES (?,?,?,?,?,?,?,?,?)`), sink.ID, sink.Workspace, firstID, lastID, len(events), statusValue,
		httpStatus, errorValue, now.Format(time.RFC3339Nano))
	if sendErr == nil {
		_, _ = e.store.DB().ExecContext(ctx, e.store.Rebind(`UPDATE governance_siem_sinks SET cursor_id=?,attempts=0,
			next_attempt_at='',last_error='',lease_owner='',lease_until='',updated_at=? WHERE id=? AND lease_owner=?`),
			lastID, now.Format(time.RFC3339Nano), sink.ID, e.nodeID)
		return
	}
	attempts := sink.Attempts + 1
	backoff := time.Second * time.Duration(1<<minInt(attempts, 8))
	if backoff > 5*time.Minute {
		backoff = 5 * time.Minute
	}
	_, _ = e.store.DB().ExecContext(ctx, e.store.Rebind(`UPDATE governance_siem_sinks SET attempts=?,next_attempt_at=?,
		last_error=?,lease_owner='',lease_until='',updated_at=? WHERE id=? AND lease_owner=?`), attempts,
		now.Add(backoff).Format(time.RFC3339Nano), errorValue, now.Format(time.RFC3339Nano), sink.ID, e.nodeID)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (e *Engine) deliverSIEMOnce() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	sinks, err := e.readySinks(ctx)
	if err != nil {
		e.logger.Warn("governance: list ready SIEM sinks", "err", err)
		return
	}
	for _, candidate := range sinks {
		sink, ok := e.claimSink(ctx, candidate)
		if !ok {
			continue
		}
		events, err := e.auditBatch(ctx, sink)
		if err != nil {
			e.completeDelivery(ctx, sink, nil, 0, err)
			continue
		}
		if len(events) == 0 {
			_, _ = e.store.DB().ExecContext(ctx, e.store.Rebind(`UPDATE governance_siem_sinks
				SET lease_owner='',lease_until='' WHERE id=? AND lease_owner=?`), sink.ID, e.nodeID)
			continue
		}
		statusCode, sendErr := e.sendSink(ctx, sink, events)
		e.completeDelivery(ctx, sink, events, statusCode, sendErr)
	}
}

func (e *Engine) TestSIEMSink(ctx context.Context, id string) (int, error) {
	sink, err := e.getSink(ctx, workspacectx.From(ctx), id)
	if err != nil {
		return 0, err
	}
	identity, _ := workspacectx.IdentityFrom(ctx)
	event := db.AuditEntry{
		Workspace: sink.Workspace, Ts: time.Now().UTC().Format(time.RFC3339Nano), Provider: "nimbus",
		Service: "governance", Action: "POST /api/v1/governance/siem/sinks/" + id + "/test",
		Principal: identity.Principal, Detail: "synthetic SIEM connectivity test", Status: http.StatusOK,
	}
	return e.sendSink(ctx, sink, []db.AuditEntry{event})
}
