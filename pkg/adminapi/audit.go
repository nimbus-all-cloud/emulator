package adminapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// mutationAudit is the single admin-API mutation audit boundary. It records
// successes and failures after authentication/workspace resolution, without
// persisting request bodies (which may contain passwords, tokens, or secrets).
func mutationAudit(d Deps, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !adminMutation(r.Method) || d.Store == nil {
			next.ServeHTTP(w, r)
			return
		}
		recorder := &auditStatusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		identity, _ := workspacectx.IdentityFrom(r.Context())
		requestID := strings.TrimSpace(r.Header.Get("X-Nimbus-Request-ID"))
		if requestID == "" {
			requestID = "admin-" + time.Now().UTC().Format("20060102T150405.000000000Z")
		}
		if err := d.Store.WriteAuditContext(r.Context(), db.AuditEntry{
			Provider:  "nimbus",
			Service:   "adminapi",
			Action:    r.Method + " /api/v1" + r.URL.Path,
			Principal: identity.Principal,
			SessionID: strings.TrimSpace(r.Header.Get(workspacectx.SessionHeader)),
			RequestID: requestID,
			Detail:    "admin API mutation (body omitted by redaction policy)",
			Status:    recorder.status,
		}); err != nil && d.Logger != nil {
			d.Logger.Warn("adminapi: write mutation audit", "err", err)
		}
	})
}

func adminMutation(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

type auditStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *auditStatusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *auditStatusWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}
