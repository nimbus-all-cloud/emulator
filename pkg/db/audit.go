package db

import (
	"context"
	"fmt"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// AuditEntry is one row of the audit log (SPEC §4.3 audit_logs).
// Action is conventionally "METHOD path".
type AuditEntry struct {
	ID        int64  `json:"id"`
	Workspace string `json:"workspace"`
	SessionID string `json:"session_id,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	Ts        string `json:"ts"`
	Provider  string `json:"provider"`
	Service   string `json:"service"`
	Action    string `json:"action"`
	Principal string `json:"principal"`
	Detail    string `json:"detail"`
	Status    int    `json:"status"`
}

// WriteAudit appends an audit row.
func (s *Store) WriteAudit(e AuditEntry) error {
	return s.WriteAuditContext(context.Background(), e)
}

func (s *Store) WriteAuditContext(ctx context.Context, e AuditEntry) error {
	if e.Ts == "" {
		e.Ts = wallNow()
	}
	e.Workspace = workspacectx.From(ctx)
	res, err := s.db.Exec(s.Rebind(`INSERT INTO audit_logs
		(workspace, session_id, request_id, ts, provider, service, action, principal, detail, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		e.Workspace, e.SessionID, e.RequestID, e.Ts, e.Provider, e.Service, e.Action, e.Principal, e.Detail, e.Status)
	if err != nil {
		return fmt.Errorf("db: write audit: %w", err)
	}
	_ = res
	return nil
}

// ListAudit returns audit rows newest-first. limit <= 0 defaults to 100.
func (s *Store) ListAudit(limit, offset int) ([]AuditEntry, error) {
	return s.ListAuditContext(context.Background(), limit, offset)
}

func (s *Store) ListAuditContext(ctx context.Context, limit, offset int) ([]AuditEntry, error) {
	return s.ListAuditFilteredContext(ctx, limit, offset, AuditFilter{})
}

// AuditFilter narrows workspace-local audit results. Empty fields preserve
// the pre-session behavior.
type AuditFilter struct {
	SessionID string
}

func (s *Store) ListAuditFilteredContext(ctx context.Context, limit, offset int, filter AuditFilter) ([]AuditEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	query := `SELECT id, workspace, session_id, request_id, ts, provider, service, action, principal, detail, status
		FROM audit_logs WHERE workspace = ?`
	args := []any{workspacectx.From(ctx)}
	if filter.SessionID != "" {
		query += ` AND session_id = ?`
		args = append(args, filter.SessionID)
	}
	query += ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := s.db.Query(s.Rebind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("db: list audit: %w", err)
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.Workspace, &e.SessionID, &e.RequestID, &e.Ts, &e.Provider, &e.Service, &e.Action, &e.Principal, &e.Detail, &e.Status); err != nil {
			return nil, fmt.Errorf("db: list audit: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RequestEntry is one row of the request inspector feed (SPEC §4.3 api_requests).
// Bodies are truncated to 4KB by the recorder.
type RequestEntry struct {
	ID           int64  `json:"id"`
	Workspace    string `json:"workspace"`
	SessionID    string `json:"session_id,omitempty"`
	RequestID    string `json:"request_id,omitempty"`
	Ts           string `json:"ts"`
	Provider     string `json:"provider"`
	Service      string `json:"service"`
	Method       string `json:"method"`
	Path         string `json:"path"`
	Status       int    `json:"status"`
	LatencyMs    int64  `json:"latency_ms"`
	Principal    string `json:"principal"`
	RequestBody  string `json:"request_body"`
	ResponseBody string `json:"response_body"`
}

// MaxCapturedBody is the request/response capture limit (SPEC §3.6).
const MaxCapturedBody = 4 * 1024

// WriteRequest appends a request-inspector row.
func (s *Store) WriteRequest(e RequestEntry) error {
	return s.WriteRequestContext(context.Background(), e)
}

func (s *Store) WriteRequestContext(ctx context.Context, e RequestEntry) error {
	if e.Ts == "" {
		e.Ts = wallNow()
	}
	e.Workspace = workspacectx.From(ctx)
	_, err := s.db.Exec(s.Rebind(`INSERT INTO api_requests
		(workspace, session_id, request_id, ts, provider, service, method, path, status, latency_ms, principal, request_body, response_body)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		e.Workspace, e.SessionID, e.RequestID, e.Ts, e.Provider, e.Service, e.Method, e.Path, e.Status, e.LatencyMs,
		e.Principal, e.RequestBody, e.ResponseBody)
	if err != nil {
		return fmt.Errorf("db: write request: %w", err)
	}
	return nil
}

// ListRequests returns inspector rows newest-first, optionally filtered by
// provider ("" = all). limit <= 0 defaults to 100.
func (s *Store) ListRequests(limit, offset int, provider string) ([]RequestEntry, error) {
	return s.ListRequestsContext(context.Background(), limit, offset, provider)
}

func (s *Store) ListRequestsContext(ctx context.Context, limit, offset int, provider string) ([]RequestEntry, error) {
	return s.ListRequestsFilteredContext(ctx, limit, offset, RequestFilter{Provider: provider})
}

// RequestFilter narrows workspace-local inspector results. Empty fields
// preserve the legacy unfiltered behavior.
type RequestFilter struct {
	Provider  string
	SessionID string
}

func (s *Store) ListRequestsFilteredContext(ctx context.Context, limit, offset int, filter RequestFilter) ([]RequestEntry, error) {
	if limit <= 0 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	q := `SELECT id, workspace, session_id, request_id, ts, provider, service, method, path, status, latency_ms, principal,
		request_body, response_body FROM api_requests WHERE workspace = ?`
	args := []any{workspacectx.From(ctx)}
	if filter.Provider != "" {
		q += ` AND provider = ?`
		args = append(args, filter.Provider)
	}
	if filter.SessionID != "" {
		q += ` AND session_id = ?`
		args = append(args, filter.SessionID)
	}
	q += ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := s.db.Query(s.Rebind(q), args...)
	if err != nil {
		return nil, fmt.Errorf("db: list requests: %w", err)
	}
	defer rows.Close()
	var out []RequestEntry
	for rows.Next() {
		var e RequestEntry
		if err := rows.Scan(&e.ID, &e.Workspace, &e.SessionID, &e.RequestID, &e.Ts, &e.Provider, &e.Service, &e.Method, &e.Path,
			&e.Status, &e.LatencyMs, &e.Principal, &e.RequestBody, &e.ResponseBody); err != nil {
			return nil, fmt.Errorf("db: list requests: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ClearRequests truncates the request inspector feed.
func (s *Store) ClearRequests() error {
	return s.ClearRequestsContext(context.Background())
}

func (s *Store) ClearRequestsContext(ctx context.Context) error {
	if _, err := s.db.Exec(s.Rebind(`DELETE FROM api_requests WHERE workspace = ?`), workspacectx.From(ctx)); err != nil {
		return fmt.Errorf("db: clear requests: %w", err)
	}
	return nil
}
