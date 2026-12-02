package sessions

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

type api struct {
	manager *Manager
	logger  *slog.Logger
}

// RegisterRoutes mounts the full-path /api/v1/sessions API on mux. The app
// wraps this mux with the same auth/RBAC/workspace boundary as the other
// extension packages.
func RegisterRoutes(mux *http.ServeMux, store *db.Store, logger *slog.Logger) {
	h := &api{manager: New(store), logger: logger}
	mux.HandleFunc("GET /api/v1/sessions", h.list)
	mux.HandleFunc("POST /api/v1/sessions", h.create)
	mux.HandleFunc("POST /api/v1/sessions/cleanup", h.cleanup)
	mux.HandleFunc("GET /api/v1/sessions/{id}", h.get)
	mux.HandleFunc("PATCH /api/v1/sessions/{id}", h.update)
	mux.HandleFunc("DELETE /api/v1/sessions/{id}", h.delete)
	mux.HandleFunc("GET /api/v1/sessions/{id}/requests", h.requests)
	mux.HandleFunc("GET /api/v1/sessions/{id}/audit", h.audit)
	mux.HandleFunc("GET /api/v1/sessions/{id}/topology", h.topology)
	mux.HandleFunc("GET /api/v1/sessions/{id}/evidence", h.evidence)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid JSON body: %w", err))
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeError(w, http.StatusBadRequest, errors.New("body must contain one JSON object"))
		return false
	}
	return true
}

func page(r *http.Request) (int, int) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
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

func statusFor(err error) int {
	switch {
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrInvalidTransition):
		return http.StatusConflict
	case strings.Contains(strings.ToLower(err.Error()), "already exists"):
		return http.StatusConflict
	case strings.Contains(err.Error(), "required"), strings.Contains(err.Error(), "must be"),
		strings.Contains(err.Error(), "invalid status"):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}

func (h *api) fail(w http.ResponseWriter, operation string, err error) {
	status := statusFor(err)
	if status >= 500 && h.logger != nil {
		h.logger.Warn("sessions: "+operation, "err", err)
	}
	writeError(w, status, err)
}

func (h *api) list(w http.ResponseWriter, r *http.Request) {
	limit, offset := page(r)
	items, err := h.manager.List(r.Context(), strings.TrimSpace(r.URL.Query().Get("status")), limit, offset)
	if err != nil {
		h.fail(w, "list", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": items, "limit": limit, "offset": offset})
}

func (h *api) create(w http.ResponseWriter, r *http.Request) {
	var input CreateInput
	if !decodeJSON(w, r, &input) {
		return
	}
	session, err := h.manager.Create(r.Context(), input)
	if err != nil {
		h.fail(w, "create", err)
		return
	}
	w.Header().Set("Location", "/api/v1/sessions/"+session.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"session": session})
}

func (h *api) get(w http.ResponseWriter, r *http.Request) {
	session, err := h.manager.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, "get", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": session})
}

func (h *api) update(w http.ResponseWriter, r *http.Request) {
	var input UpdateInput
	if !decodeJSON(w, r, &input) {
		return
	}
	session, err := h.manager.Update(r.Context(), r.PathValue("id"), input)
	if err != nil {
		h.fail(w, "update", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": session})
}

func (h *api) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.manager.Delete(r.Context(), r.PathValue("id")); err != nil {
		h.fail(w, "delete", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *api) cleanup(w http.ResponseWriter, r *http.Request) {
	count, err := h.manager.Cleanup(r.Context())
	if err != nil {
		h.fail(w, "cleanup", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": count})
}

func (h *api) requests(w http.ResponseWriter, r *http.Request) {
	if _, err := h.manager.Get(r.Context(), r.PathValue("id")); err != nil {
		h.fail(w, "session requests", err)
		return
	}
	limit, offset := page(r)
	items, err := h.manager.store.ListRequestsFilteredContext(r.Context(), limit, offset, db.RequestFilter{
		Provider: strings.TrimSpace(r.URL.Query().Get("provider")), SessionID: r.PathValue("id"),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if items == nil {
		items = []db.RequestEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": items, "limit": limit, "offset": offset})
}

func (h *api) audit(w http.ResponseWriter, r *http.Request) {
	if _, err := h.manager.Get(r.Context(), r.PathValue("id")); err != nil {
		h.fail(w, "session audit", err)
		return
	}
	limit, offset := page(r)
	items, err := h.manager.store.ListAuditFilteredContext(r.Context(), limit, offset, db.AuditFilter{SessionID: r.PathValue("id")})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if items == nil {
		items = []db.AuditEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": items, "limit": limit, "offset": offset})
}

func (h *api) topology(w http.ResponseWriter, r *http.Request) {
	topology, err := h.manager.Topology(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, "topology", err)
		return
	}
	writeJSON(w, http.StatusOK, topology)
}

func (h *api) evidence(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !sessionIDPattern.MatchString(id) {
		writeError(w, http.StatusBadRequest, errors.New("invalid session id"))
		return
	}
	if _, err := h.manager.Get(r.Context(), id); err != nil {
		h.fail(w, "evidence", err)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="nimbus-session-%s.tar.gz"`, id))
	if err := h.manager.WriteEvidence(r.Context(), id, w); err != nil {
		// Headers may already be committed by the gzip writer. Resolve existence
		// before writing in normal calls; this branch is for unexpected I/O only.
		if h.logger != nil {
			h.logger.Warn("sessions: evidence", "err", err)
		}
	}
}
