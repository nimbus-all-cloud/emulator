package conformance

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/auth"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/featuregate"
)

type Service struct {
	store    *db.Store
	features featuregate.Gate
	auth     *auth.Service
}

func NewService(store *db.Store, features featuregate.Gate) *Service {
	return &Service{store: store, features: features, auth: auth.NewService(store, nil)}
}

func RegisterPublicRoutes(mux *http.ServeMux, service *Service) {
	mux.HandleFunc("GET /api/v1/public/conformance/scores", service.latest)
	mux.HandleFunc("GET /api/v1/public/conformance/scores/history", service.history)
}

func (s *Service) Ingest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.", nil)
		return
	}
	principal := auth.PrincipalFrom(r)
	if principal == nil && s.auth.Enabled() {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Authentication is required.", nil)
		return
	}
	if principal != nil && principal.Role != auth.RoleAdmin {
		writeError(w, http.StatusForbidden, "administrator_required", "Workspace administrator role is required.", nil)
		return
	}
	report, err := DecodeReport(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_report", "The conformance report is invalid.", map[string]any{"reason": err.Error()})
		return
	}
	score := Project(report)
	if err := s.ingest(r.Context(), score); err != nil {
		writeError(w, http.StatusInternalServerError, "persistence_failed", "The conformance score could not be stored.", nil)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"score": score})
}

func (s *Service) latest(w http.ResponseWriter, r *http.Request) {
	if !s.publicEnabled() {
		writeError(w, http.StatusNotFound, "not_found", "Not found.", nil)
		return
	}
	score, err := s.Latest(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "score_read_failed", "The latest conformance score could not be retrieved.", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"score": score, "methodology": Methodology})
}

func (s *Service) history(w http.ResponseWriter, r *http.Request) {
	if !s.publicEnabled() {
		writeError(w, http.StatusNotFound, "not_found", "Not found.", nil)
		return
	}
	limit := 25
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_limit", "Limit must be an integer between 1 and 100.", nil)
			return
		}
		limit = parsed
	}
	items, next, err := s.History(r.Context(), r.URL.Query().Get("cursor"), limit)
	if errors.Is(err, ErrInvalidCursor) {
		writeError(w, http.StatusBadRequest, "invalid_cursor", "The history cursor is invalid.", nil)
		return
	}
	if errors.Is(err, ErrInvalidLimit) {
		writeError(w, http.StatusBadRequest, "invalid_limit", "Limit must be an integer between 1 and 100.", nil)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "history_read_failed", "Conformance score history could not be retrieved.", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": next})
}

func (s *Service) publicEnabled() bool {
	return s.features != nil && s.features.Enabled(featuregate.PublicConformancePortal)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, code, message string, details map[string]any) {
	writeJSON(w, status, map[string]any{"error": map[string]any{
		"code": code, "message": message, "details": details,
	}})
}

type bufferedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *bufferedResponse) Header() http.Header { return w.header }
func (w *bufferedResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *bufferedResponse) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(data)
}

func StructuredErrors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buffer := &bufferedResponse{header: make(http.Header)}
		next.ServeHTTP(buffer, r)
		for key, values := range buffer.header {
			w.Header()[key] = values
		}
		if buffer.status < 400 {
			if buffer.status == 0 {
				buffer.status = http.StatusOK
			}
			w.WriteHeader(buffer.status)
			_, _ = w.Write(buffer.body.Bytes())
			return
		}
		message := http.StatusText(buffer.status)
		var payload map[string]any
		if json.Unmarshal(buffer.body.Bytes(), &payload) == nil {
			switch value := payload["error"].(type) {
			case string:
				message = value
			case map[string]any:
				if text, ok := value["message"].(string); ok {
					message = text
				}
				if _, hasCode := value["code"]; hasCode {
					w.WriteHeader(buffer.status)
					_, _ = w.Write(buffer.body.Bytes())
					return
				}
			}
		}
		writeError(w, buffer.status, strings.ToLower(strings.ReplaceAll(http.StatusText(buffer.status), " ", "_")), message, nil)
	})
}
