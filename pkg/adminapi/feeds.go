package adminapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// --- shared helpers ---------------------------------------------------------

// writeError emits a JSON error body.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// logErr logs a handler error when a logger is configured.
func (d Deps) logErr(op string, err error) {
	if d.Logger != nil {
		d.Logger.Warn("adminapi: "+op, "err", err)
	}
}

// pageParams parses limit/offset query params: default limit 100, max 1000.
func pageParams(r *http.Request) (limit, offset int) {
	limit, offset = 100, 0
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			offset = n
		}
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// --- links ------------------------------------------------------------------

// handleLinks serves GET /links (SPEC §8.1 topology edges).
func (d Deps) handleLinks(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	links, err := d.Store.ListLinksContext(r.Context())
	if err != nil {
		d.logErr("list links", err)
		writeError(w, http.StatusInternalServerError, "list links failed")
		return
	}
	if links == nil {
		links = []db.Link{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"links": links})
}

// --- audit ------------------------------------------------------------------

// handleAudit serves GET /audit?limit=&offset=.
func (d Deps) handleAudit(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	limit, offset := pageParams(r)
	entries, err := d.Store.ListAuditFilteredContext(r.Context(), limit, offset, db.AuditFilter{
		SessionID: r.URL.Query().Get("session_id"),
	})
	if err != nil {
		d.logErr("list audit", err)
		writeError(w, http.StatusInternalServerError, "list audit failed")
		return
	}
	if entries == nil {
		entries = []db.AuditEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries, "limit": limit, "offset": offset,
	})
}

// --- request inspector ------------------------------------------------------

// handleListRequests serves GET /requests?limit=&offset=&provider=.
func (d Deps) handleListRequests(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	limit, offset := pageParams(r)
	entries, err := d.Store.ListRequestsFilteredContext(r.Context(), limit, offset, db.RequestFilter{
		Provider: r.URL.Query().Get("provider"), SessionID: r.URL.Query().Get("session_id"),
	})
	if err != nil {
		d.logErr("list requests", err)
		writeError(w, http.StatusInternalServerError, "list requests failed")
		return
	}
	if entries == nil {
		entries = []db.RequestEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"requests": entries, "limit": limit, "offset": offset,
	})
}

// handleClearRequests serves DELETE /requests: truncate the inspector feed.
func (d Deps) handleClearRequests(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	if err := d.Store.ClearRequestsContext(r.Context()); err != nil {
		d.logErr("clear requests", err)
		writeError(w, http.StatusInternalServerError, "clear requests failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cleared": true})
}

// handleStreamRequests serves GET /requests/stream as server-sent events:
// new api_requests rows are emitted roughly once per second until the client
// disconnects.
func (d Deps) handleStreamRequests(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, ": nimbus request stream\n\n")
	flusher.Flush()

	// Start after the newest existing row so only fresh rows are pushed.
	var lastID int64
	filter := db.RequestFilter{SessionID: r.URL.Query().Get("session_id")}
	if latest, err := d.Store.ListRequestsFilteredContext(r.Context(), 1, 0, filter); err == nil && len(latest) > 0 {
		lastID = latest[0].ID
	}
	// Honor an explicit resume cursor via Last-Event-ID.
	if h := r.Header.Get("Last-Event-ID"); h != "" {
		if n, err := strconv.ParseInt(h, 10, 64); err == nil {
			lastID = n
		}
	}

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
		rows, err := d.requestsAfter(r, lastID, 100, filter.SessionID)
		if err != nil {
			d.logErr("stream requests", err)
			continue
		}
		for _, e := range rows {
			b, err := json.Marshal(e)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "id: %d\nevent: request\ndata: %s\n\n", e.ID, b)
			if e.ID > lastID {
				lastID = e.ID
			}
		}
		flusher.Flush()
	}
}

// requestsAfter returns api_requests rows with id > afterID, oldest-first,
// capped at limit. It queries through Store.DB/Rebind so no internal/db
// changes are required for the SSE tail.
func (d Deps) requestsAfter(r *http.Request, afterID int64, limit int, sessionID string) ([]db.RequestEntry, error) {
	workspace := workspacectx.From(r.Context())
	query := `SELECT id, workspace, session_id, request_id, ts, provider, service,
		method, path, status, latency_ms, principal, request_body, response_body
		FROM api_requests WHERE workspace = ? AND id > ?`
	args := []any{workspace, afterID}
	if sessionID != "" {
		query += ` AND session_id = ?`
		args = append(args, sessionID)
	}
	query += ` ORDER BY id ASC LIMIT ?`
	args = append(args, limit)
	rows, err := d.Store.DB().Query(d.Store.Rebind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []db.RequestEntry
	for rows.Next() {
		var e db.RequestEntry
		if err := rows.Scan(&e.ID, &e.Workspace, &e.SessionID, &e.RequestID, &e.Ts, &e.Provider, &e.Service, &e.Method, &e.Path,
			&e.Status, &e.LatencyMs, &e.Principal, &e.RequestBody, &e.ResponseBody); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
