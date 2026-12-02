package auth

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/internalcall"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// Guard wraps the /api/v1 admin mux (mounted after StripPrefix, so it sees
// paths like "/health", "/users", "/auth/login").
//
// Behavior:
//   - Auth disabled (unconfigured source default): pass-through.
//   - Exempt: GET /health, GET /ready, and everything under /auth/* (those handlers do
//     their own checks; the principal is still identified and attached).
//   - Otherwise a principal is required (401) and RBAC is enforced (403):
//     admin everything; /users/** admin-only; GET read-only ok for all
//     authenticated roles; other methods require developer+.
func (s *Service) Guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.st == nil || !s.Enabled() {
			next.ServeHTTP(w, r.WithContext(workspacectx.With(r.Context(), workspacectx.DefaultName)))
			return
		}
		s.EnsureBootstrap()
		p := s.identify(r)
		path := r.URL.Path
		if path == "/health" || path == "/ready" || strings.HasPrefix(path, "/auth/") || strings.HasPrefix(path, "/scim/v2/") {
			next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
			return
		}
		if p == nil {
			s.auditDeniedMutation(r, nil, "", "", http.StatusUnauthorized, "authentication required")
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if !roleAllows(p.Role, r.Method, path) {
			s.auditDeniedMutation(r, p, "", "", http.StatusForbidden, "insufficient role: "+p.Role)
			writeError(w, http.StatusForbidden, "insufficient role: "+p.Role)
			return
		}
		ctx := WithPrincipal(r.Context(), p)
		if workspaceOptionalPath(path) {
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		scoped, status, err := s.scopePrincipal(r, p)
		if err != nil {
			s.auditDeniedMutation(r, p, "", "", status, err.Error())
			writeError(w, status, err.Error())
			return
		}
		ctx = WithPrincipal(r.Context(), scoped)
		ctx = workspacectx.With(ctx, scoped.Workspace)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func workspaceOptionalPath(path string) bool {
	return path == "/users" || strings.HasPrefix(path, "/users/") ||
		path == "/tokens" || strings.HasPrefix(path, "/tokens/") ||
		path == "/identity" || strings.HasPrefix(path, "/identity/") ||
		path == "/workspaces" || strings.HasPrefix(path, "/workspaces/") ||
		path == "/license"
}

// scopePrincipal applies strict workspace selection. API tokens are bound to
// their stored workspace; browser sessions must select one explicitly.
func (s *Service) scopePrincipal(r *http.Request, p *Principal) (*Principal, int, error) {
	header := strings.TrimSpace(r.Header.Get(workspacectx.Header))
	copy := *p
	if p.Kind == "token" {
		name := p.Workspace
		if name == "" {
			name = workspacectx.DefaultName
		}
		if header != "" && header != name {
			return nil, http.StatusForbidden, fmt.Errorf("token is bound to workspace %q", name)
		}
		if ok, err := s.workspaces.Exists(name); err != nil || !ok {
			return nil, http.StatusForbidden, fmt.Errorf("token workspace %q is unavailable", name)
		}
		copy.Workspace = name
		return &copy, 0, nil
	}
	if header == "" {
		return nil, http.StatusBadRequest, fmt.Errorf("%s is required", workspacectx.Header)
	}
	if err := workspacectx.Validate(header); err != nil {
		return nil, http.StatusBadRequest, err
	}
	if ok, err := s.workspaces.Exists(header); err != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("workspace lookup failed")
	} else if !ok {
		return nil, http.StatusNotFound, fmt.Errorf("workspace %q not found", header)
	}
	copy.Workspace = header
	if p.Role == RoleAdmin {
		return &copy, 0, nil
	}
	memberRole, err := s.workspaces.Role(header, p.Username)
	if err != nil && err != sql.ErrNoRows {
		return nil, http.StatusInternalServerError, fmt.Errorf("workspace membership lookup failed")
	}
	u, userErr := s.userByUsername(p.Username)
	if userErr != nil {
		return nil, http.StatusInternalServerError, fmt.Errorf("external workspace membership lookup failed")
	}
	if u != nil {
		externalRole, externalErr := s.externalWorkspaceRole(u.ID, header)
		if externalErr != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("external workspace membership lookup failed")
		}
		if roleRank(externalRole) > roleRank(memberRole) {
			memberRole = externalRole
		}
	}
	if memberRole == "" {
		return nil, http.StatusForbidden, fmt.Errorf("not a member of workspace %q", header)
	}
	if roleRank(memberRole) < roleRank(copy.Role) {
		copy.Role = memberRole
	}
	if !roleAllows(copy.Role, r.Method, r.URL.Path) {
		return nil, http.StatusForbidden, fmt.Errorf("insufficient workspace role: %s", copy.Role)
	}
	return &copy, 0, nil
}

// roleAllows is the RBAC matrix for the admin API.
func roleAllows(role, method, path string) bool {
	if role == RoleAdmin {
		return true
	}
	// User administration is admin-only.
	if path == "/users" || strings.HasPrefix(path, "/users/") {
		return false
	}
	// Directory mappings and provisioning configuration are admin-only.
	if path == "/identity" || strings.HasPrefix(path, "/identity/") {
		return false
	}
	// viewer is read-only; developer may mutate everything else (including
	// self-scoped /tokens management).
	if method == http.MethodGet || method == http.MethodHead {
		return roleRank(role) >= roleRank(RoleViewer)
	}
	return roleRank(role) >= roleRank(RoleDeveloper)
}

// identify resolves the caller: `Authorization: Bearer` (API token `nim_…`
// or a session token) first, then the nim_sess cookie.
func (s *Service) identify(r *http.Request) *Principal {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		tok := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
		if strings.HasPrefix(tok, tokenPrefix) {
			if p, ok := s.principalFromToken(tok); ok {
				return p
			}
			return nil
		}
		if p, ok := s.verifySession(tok); ok {
			return p
		}
		return nil
	}
	if c, err := r.Cookie(SessionCookie); err == nil {
		if p, ok := s.verifySession(c.Value); ok {
			return p
		}
	}
	return nil
}

// ProviderInterceptor enforces authentication and workspace authorization on
// every provider call whenever auth is enabled. SDK traffic uses a
// workspace-bound X-Nimbus-Token so native cloud Authorization headers remain
// untouched; same-origin dashboard traffic may use its signed user session.
// When auth is disabled, provider traffic remains backward-compatible and is
// assigned to the default workspace.
func (s *Service) ProviderInterceptor() gateway.Interceptor {
	return func(provider, service string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Fidelity replay already carries an in-process resolved workspace and
			// identity. The private context marker cannot be supplied over HTTP.
			if internalcall.Trusted(r.Context()) {
				next.ServeHTTP(w, r)
				return
			}
			if !s.Enabled() {
				next.ServeHTTP(w, r.WithContext(workspacectx.With(r.Context(), workspacectx.DefaultName)))
				return
			}
			p, ok, credentialSource := s.providerPrincipal(r)
			if !ok {
				hint := providerCredentialHint(credentialSource)
				s.logProviderDenial(r, nil, provider, service, credentialSource, http.StatusUnauthorized, "authentication required", hint)
				s.auditDeniedMutation(r, nil, provider, service, http.StatusUnauthorized, "authentication required")
				writeProviderAuthError(w, provider, service, http.StatusUnauthorized, "authentication required", hint)
				return
			}
			scoped, status, err := s.scopePrincipal(r, p)
			if err != nil {
				hint := "check the selected dashboard workspace and membership"
				s.logProviderDenial(r, p, provider, service, credentialSource, status, err.Error(), hint)
				s.auditDeniedMutation(r, p, provider, service, status, err.Error())
				writeProviderAuthError(w, provider, service, status, err.Error(), hint)
				return
			}
			if !scopeAllows(scoped.ServiceScopes, provider, service) {
				hint := "use a token scoped for " + provider + "/" + service
				s.logProviderDenial(r, scoped, provider, service, credentialSource, http.StatusForbidden, "token service scope denied", hint)
				s.auditDeniedMutation(r, scoped, provider, service, http.StatusForbidden, "token service scope denied")
				writeProviderAuthError(w, provider, service, http.StatusForbidden, "token service scope denied", hint)
				return
			}
			if enabled, err := s.workspaces.ServiceEnabled(scoped.Workspace, provider, service); err != nil || !enabled {
				hint := "enable " + provider + "/" + service + " in workspace settings"
				s.logProviderDenial(r, scoped, provider, service, credentialSource, http.StatusForbidden, "service disabled for workspace", hint)
				s.auditDeniedMutation(r, scoped, provider, service, http.StatusForbidden, "service disabled for workspace")
				writeProviderAuthError(w, provider, service, http.StatusForbidden, "service disabled for workspace", hint)
				return
			}
			if scoped.Role == RoleViewer && r.Method != http.MethodGet && r.Method != http.MethodHead {
				hint := "ask a workspace owner for developer access"
				s.logProviderDenial(r, scoped, provider, service, credentialSource, http.StatusForbidden, "viewer principal is read-only", hint)
				s.auditDeniedMutation(r, scoped, provider, service, http.StatusForbidden, "viewer principal is read-only")
				writeProviderAuthError(w, provider, service, http.StatusForbidden, "viewer principal is read-only", hint)
				return
			}
			ctx := WithPrincipal(r.Context(), scoped)
			ctx = workspacectx.With(ctx, scoped.Workspace)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// providerPrincipal keeps the cloud Authorization boundary intact while
// allowing the dashboard to use the same signed session it uses for admin
// routes. Explicit X-Nimbus-Token values never fall back to a browser session,
// so a bad SDK credential cannot be masked by an unrelated cookie.
func (s *Service) providerPrincipal(r *http.Request) (*Principal, bool, string) {
	if token := strings.TrimSpace(r.Header.Get(workspacectx.TokenHeader)); token != "" {
		principal, ok := s.principalFromProviderCredential(token)
		return principal, ok, "x-nimbus-token"
	}

	authorization := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(authorization, "Bearer ") {
		token := strings.TrimSpace(strings.TrimPrefix(authorization, "Bearer "))
		if principal, ok := s.principalFromProviderCredential(token); ok {
			return principal, true, "bearer-api-token"
		}
		if strings.HasPrefix(token, tokenPrefix) {
			return nil, false, "bearer-api-token"
		}
		principal, ok := s.verifySession(token)
		return principal, ok, "bearer-session"
	}

	if cookie, err := r.Cookie(SessionCookie); err == nil {
		principal, ok := s.verifySession(cookie.Value)
		return principal, ok, "session-cookie"
	}
	return nil, false, "none"
}

func providerCredentialHint(source string) string {
	switch source {
	case "bearer-session", "session-cookie":
		return "dashboard session is invalid or expired; sign in again"
	case "x-nimbus-token", "bearer-api-token":
		return "check that the Nimbus API token is valid, unexpired, and workspace-bound"
	default:
		return "use the bundled nimbus proxy endpoint (default http://localhost:1705) or send X-Nimbus-Token"
	}
}

// logProviderDenial writes actionable, credential-free context to the process
// log. The durable audit remains authoritative; this record lets an operator
// diagnose a dashboard or SDK failure without first querying the database.
func (s *Service) logProviderDenial(r *http.Request, principal *Principal, provider, service, credentialSource string, status int, reason, hint string) {
	username := "anonymous"
	role := ""
	workspace := strings.TrimSpace(r.Header.Get(workspacectx.Header))
	if principal != nil {
		username = principal.Username
		role = principal.Role
		if principal.Workspace != "" {
			workspace = principal.Workspace
		}
	}
	s.log.Warn("auth: provider request denied",
		"method", r.Method,
		"path", r.URL.Path,
		"provider", provider,
		"service", service,
		"status", status,
		"reason", reason,
		"hint", hint,
		"credential_source", credentialSource,
		"principal", username,
		"role", role,
		"workspace", workspace,
		"request_id", strings.TrimSpace(r.Header.Get("X-Nimbus-Request-ID")),
	)
}

// principalFromProviderCredential resolves normal durable API tokens and the
// process-local credential used by the official container's bundled SDK
// proxy. Keeping the latter out of identify() is the important boundary: a
// request forwarded to an admin route cannot turn the proxy credential into a
// dashboard session or an administrative Bearer token.
func (s *Service) principalFromProviderCredential(plain string) (*Principal, bool) {
	internal := strings.TrimSpace(os.Getenv(internalProxyTokenEnv))
	if internal != "" && len(plain) == len(internal) && subtle.ConstantTimeCompare([]byte(plain), []byte(internal)) == 1 {
		workspace := strings.TrimSpace(os.Getenv("NIMBUS_PROXY_WORKSPACE"))
		if workspace == "" {
			workspace = workspacectx.DefaultName
		}
		return &Principal{
			Kind:      "token",
			Username:  "docker-sdk-proxy",
			Role:      RoleDeveloper,
			Workspace: workspace,
			TokenName: "embedded-sdk-proxy",
		}, true
	}
	return s.principalFromToken(plain)
}

func scopeAllows(scopes []string, provider, service string) bool {
	if len(scopes) == 0 {
		return true
	}
	want := provider + "/" + service
	for _, scope := range scopes {
		if scope == "*" || scope == "*/*" || scope == want || scope == provider+"/*" {
			return true
		}
	}
	return false
}

func writeProviderAuthError(w http.ResponseWriter, provider, service string, status int, message, hint string) {
	// S3 clients expect REST-XML errors. Returning JSON made the AWS CLI hide
	// Nimbus's actionable hint and report only the numeric HTTP status.
	if provider == "aws" && service == "s3" {
		code := "NimbusAuthenticationError"
		switch status {
		case http.StatusUnauthorized:
			code = "Unauthorized"
		case http.StatusForbidden:
			code = "AccessDenied"
		}
		if hint != "" {
			message += "; " + hint
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(status)
		_ = xml.NewEncoder(w).Encode(struct {
			XMLName xml.Name `xml:"Error"`
			Code    string   `xml:"Code"`
			Message string   `xml:"Message"`
		}{Code: code, Message: message})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	body := map[string]string{"error": message}
	if hint != "" {
		body["hint"] = hint
	}
	_ = json.NewEncoder(w).Encode(body)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
