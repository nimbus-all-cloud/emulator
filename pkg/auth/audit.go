package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// auditDeniedMutation records authorization failures that stop before the
// normal gateway/admin audit middleware. Request bodies and credentials are
// intentionally omitted; the status and denial reason are sufficient
// evidence without turning the audit trail into a secret store.
func (s *Service) auditDeniedMutation(r *http.Request, p *Principal, provider, service string, status int, reason string) {
	if s == nil || s.st == nil || !authMutation(r.Method) {
		return
	}
	workspace := workspacectx.DefaultName
	if p != nil && p.Workspace != "" {
		workspace = p.Workspace
	} else if requested := strings.TrimSpace(r.Header.Get(workspacectx.Header)); workspacectx.Validate(requested) == nil {
		// Only write into a claimed workspace when it really exists. This keeps
		// arbitrary unauthenticated labels from creating misleading tenant logs.
		if exists, err := s.workspaces.Exists(requested); err == nil && exists {
			workspace = requested
		}
	}

	ctx := workspacectx.With(context.Background(), workspace)
	principal := "anonymous"
	if p != nil {
		principal = p.Username
		ctx = WithPrincipal(ctx, p)
	}
	requestID := strings.TrimSpace(r.Header.Get("X-Nimbus-Request-ID"))
	if requestID == "" {
		requestID = "denied_" + newID()
	}
	action := r.Method + " " + r.URL.Path
	if provider == "" {
		provider = "nimbus"
		service = "adminapi"
		action = r.Method + " /api/v1" + r.URL.Path
	}
	if err := s.st.WriteAuditContext(ctx, db.AuditEntry{
		Provider:  provider,
		Service:   service,
		Action:    action,
		Principal: principal,
		SessionID: strings.TrimSpace(r.Header.Get(workspacectx.SessionHeader)),
		RequestID: requestID,
		Detail:    "authorization denied: " + reason + " (body omitted by redaction policy)",
		Status:    status,
	}); err != nil {
		s.log.Warn("auth: write denied-mutation audit", "err", err, "status", status, "action", action)
	}
}

func authMutation(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}
