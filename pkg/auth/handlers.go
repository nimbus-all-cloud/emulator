package auth

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// Mount binds a Go 1.22 ServeMux pattern (relative to /api/v1) to a handler.
type Mount struct {
	Pattern string
	Handler http.Handler
}

// Mounts returns the auth admin routes. Every handler except GET
// /auth/config answers 404 while auth is disabled (SPEC-PHASE2 §1).
func (s *Service) Mounts() []Mount {
	h := &handlers{s: s}
	return []Mount{
		{Pattern: "GET /auth/config", Handler: http.HandlerFunc(h.config)},
		{Pattern: "POST /auth/login", Handler: http.HandlerFunc(h.login)},
		{Pattern: "GET /auth/me", Handler: http.HandlerFunc(h.me)},
		{Pattern: "POST /auth/logout", Handler: http.HandlerFunc(h.logout)},
		{Pattern: "GET /auth/oidc/login", Handler: http.HandlerFunc(h.oidcLogin)},
		{Pattern: "GET /auth/oidc/callback", Handler: http.HandlerFunc(h.oidcCallback)},
		{Pattern: "GET /auth/saml/login", Handler: http.HandlerFunc(h.samlLogin)},
		{Pattern: "POST /auth/saml/acs", Handler: http.HandlerFunc(h.samlACS)},
		{Pattern: "GET /auth/saml/metadata", Handler: http.HandlerFunc(h.samlMetadata)},
		{Pattern: "GET /users", Handler: http.HandlerFunc(h.listUsers)},
		{Pattern: "POST /users", Handler: http.HandlerFunc(h.createUser)},
		{Pattern: "PATCH /users/{id}", Handler: http.HandlerFunc(h.updateUser)},
		{Pattern: "DELETE /users/{id}", Handler: http.HandlerFunc(h.deleteUser)},
		{Pattern: "GET /identity/group-mappings", Handler: http.HandlerFunc(h.listGroupMappings)},
		{Pattern: "POST /identity/group-mappings", Handler: http.HandlerFunc(h.createGroupMapping)},
		{Pattern: "PUT /identity/group-mappings/{id}", Handler: http.HandlerFunc(h.updateGroupMapping)},
		{Pattern: "DELETE /identity/group-mappings/{id}", Handler: http.HandlerFunc(h.deleteGroupMapping)},
		{Pattern: "GET /scim/v2/ServiceProviderConfig", Handler: http.HandlerFunc(h.scimServiceProviderConfig)},
		{Pattern: "GET /scim/v2/ResourceTypes", Handler: http.HandlerFunc(h.scimResourceTypes)},
		{Pattern: "GET /scim/v2/Schemas", Handler: http.HandlerFunc(h.scimSchemas)},
		{Pattern: "GET /scim/v2/Schemas/{id}", Handler: http.HandlerFunc(h.scimSchema)},
		{Pattern: "GET /scim/v2/Users", Handler: http.HandlerFunc(h.scimListUsers)},
		{Pattern: "POST /scim/v2/Users", Handler: http.HandlerFunc(h.scimCreateUser)},
		{Pattern: "GET /scim/v2/Users/{id}", Handler: http.HandlerFunc(h.scimGetUser)},
		{Pattern: "PUT /scim/v2/Users/{id}", Handler: http.HandlerFunc(h.scimReplaceUser)},
		{Pattern: "PATCH /scim/v2/Users/{id}", Handler: http.HandlerFunc(h.scimPatchUser)},
		{Pattern: "DELETE /scim/v2/Users/{id}", Handler: http.HandlerFunc(h.scimDeleteUser)},
		{Pattern: "GET /scim/v2/Groups", Handler: http.HandlerFunc(h.scimListGroups)},
		{Pattern: "POST /scim/v2/Groups", Handler: http.HandlerFunc(h.scimCreateGroup)},
		{Pattern: "GET /scim/v2/Groups/{id}", Handler: http.HandlerFunc(h.scimGetGroup)},
		{Pattern: "PUT /scim/v2/Groups/{id}", Handler: http.HandlerFunc(h.scimReplaceGroup)},
		{Pattern: "PATCH /scim/v2/Groups/{id}", Handler: http.HandlerFunc(h.scimPatchGroup)},
		{Pattern: "DELETE /scim/v2/Groups/{id}", Handler: http.HandlerFunc(h.scimDeleteGroup)},
		{Pattern: "GET /tokens", Handler: http.HandlerFunc(h.listTokens)},
		{Pattern: "POST /tokens", Handler: http.HandlerFunc(h.createToken)},
		{Pattern: "DELETE /tokens/{id}", Handler: http.HandlerFunc(h.deleteToken)},
	}
}

type handlers struct{ s *Service }

// enabled404 enforces "auth routes return 404 while disabled".
func (h *handlers) enabled404(w http.ResponseWriter) bool {
	if h.s.Enabled() {
		return false
	}
	writeError(w, http.StatusNotFound, "auth is disabled")
	return true
}

func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil || (len(body) > 0 && json.Unmarshal(body, v) != nil) {
		writeError(w, http.StatusBadRequest, "body must be a JSON object")
		return false
	}
	return true
}

func userView(u *User) map[string]any {
	return map[string]any{
		"id": u.ID, "username": u.Username, "display_name": u.DisplayName,
		"role": u.Role, "oidc": u.OIDC, "active": u.Active,
		"created_at": u.CreatedAt, "updated_at": u.UpdatedAt,
	}
}

// --- public auth endpoints ----------------------------------------------------

// config serves GET /api/v1/auth/config — public, always 200 so the SPA can
// decide whether to show the login gate and the SSO button.
func (h *handlers) config(w http.ResponseWriter, r *http.Request) {
	_, oidc := OIDCConfigFromEnv()
	_, samlConfigured := SAMLConfigFromEnv()
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_enabled":    h.s.Enabled(),
		"oidc_configured": oidc,
		"saml_configured": samlConfigured,
		"scim_configured": scimToken() != "",
		"password_login":  true,
	})
}

// login serves POST /api/v1/auth/login {username, password}. On success it
// sets the nim_sess cookie AND returns the session token so non-browser
// clients can use it as a Bearer credential.
func (h *handlers) login(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	h.s.EnsureBootstrap()
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	throttleKey := loginThrottleKey(r, req.Username)
	if retryAfter, locked := h.s.throttle.check(throttleKey); locked {
		w.Header().Set("Retry-After", strconv.Itoa(int(retryAfter.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too many failed login attempts; try again later")
		return
	}
	u, err := h.s.userByUsername(strings.TrimSpace(req.Username))
	if err != nil {
		h.s.log.Warn("auth: login lookup", "err", err)
		writeError(w, http.StatusInternalServerError, "login failed")
		return
	}
	if u == nil || !u.Active || u.PasswordHash == "" {
		h.s.throttle.recordFailure(throttleKey)
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	valid, upgrade := verifyPassword(req.Password, u.PasswordHash)
	if !valid {
		h.s.throttle.recordFailure(throttleKey)
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	h.s.throttle.reset(throttleKey)
	if upgrade {
		if err := h.s.upgradePasswordHash(u.ID, req.Password, u.PasswordHash); err != nil {
			h.s.log.Warn("auth: upgrade password hash", "username", u.Username, "err", err)
		}
	}
	sess := h.s.mintSession(u.Username)
	setSessionCookie(w, sess, sessionTTL)
	writeJSON(w, http.StatusOK, map[string]any{"user": userView(u), "session": sess})
}

// me serves GET /api/v1/auth/me — the current principal.
func (h *handlers) me(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	p := PrincipalFrom(r)
	if p == nil {
		p = h.s.identify(r) // direct mux use without Guard
	}
	if p == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}
	out := map[string]any{"principal": p}
	if p.Kind == "user" {
		if u, err := h.s.userByUsername(p.Username); err == nil && u != nil {
			out["user"] = userView(u)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// logout serves POST /api/v1/auth/logout — clears the session cookie.
func (h *handlers) logout(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	setSessionCookie(w, "", -1)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func setSessionCookie(w http.ResponseWriter, value string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(maxAge.Seconds()),
		Expires:  now().Add(maxAge),
	})
}

// --- user administration (admin only; enforced by Guard) ----------------------

func (h *handlers) listUsers(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	users, err := h.s.ListUsers()
	if err != nil {
		h.s.log.Warn("auth: list users", "err", err)
		writeError(w, http.StatusInternalServerError, "list users failed")
		return
	}
	out := make([]map[string]any, 0, len(users))
	for _, u := range users {
		out = append(out, userView(u))
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

func (h *handlers) createUser(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Role        string `json:"role"`
		Password    string `json:"password"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Username) == "" {
		writeError(w, http.StatusBadRequest, "username is required")
		return
	}
	if req.Role == "" {
		req.Role = RoleViewer
	}
	if !validRole(req.Role) {
		writeError(w, http.StatusBadRequest, "role must be admin, developer or viewer")
		return
	}
	if len(req.Password) < 8 {
		writeError(w, http.StatusBadRequest, "password must be at least 8 characters")
		return
	}
	u, err := h.s.CreateUser(req.Username, req.DisplayName, req.Role, req.Password, "")
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeError(w, http.StatusConflict, "username already exists")
			return
		}
		h.s.log.Warn("auth: create user", "err", err)
		writeError(w, http.StatusInternalServerError, "create user failed")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": userView(u)})
}

func (h *handlers) updateUser(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	var req struct {
		DisplayName string `json:"display_name"`
		Role        string `json:"role"`
		Password    string `json:"password"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Role != "" && !validRole(req.Role) {
		writeError(w, http.StatusBadRequest, "role must be admin, developer or viewer")
		return
	}
	if req.Password != "" && len(req.Password) < 8 {
		writeError(w, http.StatusBadRequest, "password must be at least 8 characters")
		return
	}
	u, err := h.s.UpdateUser(r.PathValue("id"), req.DisplayName, req.Role, req.Password)
	if err != nil {
		h.s.log.Warn("auth: update user", "err", err)
		writeError(w, http.StatusInternalServerError, "update user failed")
		return
	}
	if u == nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": userView(u)})
}

func (h *handlers) deleteUser(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	err := h.s.DeleteUser(r.PathValue("id"))
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeError(w, http.StatusNotFound, "user not found")
		case strings.Contains(err.Error(), "last admin"):
			writeError(w, http.StatusConflict, err.Error())
		default:
			h.s.log.Warn("auth: delete user", "err", err)
			writeError(w, http.StatusInternalServerError, "delete user failed")
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- API tokens (self or admin; role-gated by Guard) --------------------------

func (h *handlers) listTokens(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	p := PrincipalFrom(r)
	owner := ""
	if p == nil || p.Role != RoleAdmin {
		if p == nil {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		owner = p.Username // non-admin sees only own tokens
	}
	tokens, err := h.s.ListTokens(owner)
	if err != nil {
		h.s.log.Warn("auth: list tokens", "err", err)
		writeError(w, http.StatusInternalServerError, "list tokens failed")
		return
	}
	if tokens == nil {
		tokens = []*Token{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": tokens})
}

func (h *handlers) createToken(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	p := PrincipalFrom(r)
	if p == nil {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var req struct {
		Name          string   `json:"name"`
		Role          string   `json:"role"`
		Workspace     string   `json:"workspace"`
		ServiceScopes []string `json:"service_scopes"`
		ExpiresInS    int64    `json:"expires_in_s"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	role := req.Role
	if role == "" {
		role = p.Role
	}
	if !validRole(role) {
		writeError(w, http.StatusBadRequest, "role must be admin, developer or viewer")
		return
	}
	if req.Workspace == "" {
		req.Workspace = workspacectx.DefaultName
	}
	if err := workspacectx.Validate(req.Workspace); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if exists, err := h.s.workspaces.Exists(req.Workspace); err != nil {
		writeError(w, http.StatusInternalServerError, "workspace lookup failed")
		return
	} else if !exists {
		writeError(w, http.StatusBadRequest, "workspace not found")
		return
	}
	if p.Role != RoleAdmin {
		if _, err := h.s.workspaces.Role(req.Workspace, p.Username); err != nil {
			writeError(w, http.StatusForbidden, "not a member of token workspace")
			return
		}
	}
	for _, scope := range req.ServiceScopes {
		parts := strings.Split(scope, "/")
		if scope != "*" && scope != "*/*" && (len(parts) != 2 || parts[0] == "" || parts[1] == "") {
			writeError(w, http.StatusBadRequest, "service_scopes entries must be provider/service, provider/*, or *")
			return
		}
	}
	// No privilege escalation: a caller cannot mint a token above its own role.
	if roleRank(role) > roleRank(p.Role) {
		writeError(w, http.StatusForbidden, "cannot create a token with a role above your own")
		return
	}
	var expiresIn time.Duration
	if req.ExpiresInS > 0 {
		expiresIn = time.Duration(req.ExpiresInS) * time.Second
	}
	tok, plain, err := h.s.CreateTokenWithScopes(req.Name, role, req.Workspace, p.Username, req.ServiceScopes, expiresIn)
	if err != nil {
		h.s.log.Warn("auth: create token", "err", err)
		writeError(w, http.StatusInternalServerError, "create token failed")
		return
	}
	// The plaintext token is returned exactly once, here.
	writeJSON(w, http.StatusCreated, map[string]any{"token": tok, "plaintext": plain})
}

func (h *handlers) deleteToken(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	p := PrincipalFrom(r)
	if p == nil {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	tok, err := h.s.TokenByID(r.PathValue("id"))
	if err != nil {
		h.s.log.Warn("auth: load token", "err", err)
		writeError(w, http.StatusInternalServerError, "delete token failed")
		return
	}
	if tok == nil {
		writeError(w, http.StatusNotFound, "token not found")
		return
	}
	// self or admin
	if p.Role != RoleAdmin && tok.Owner != p.Username {
		writeError(w, http.StatusForbidden, "can only revoke your own tokens")
		return
	}
	if err := h.s.DeleteToken(tok.ID); err != nil {
		h.s.log.Warn("auth: delete token", "err", err)
		writeError(w, http.StatusInternalServerError, "delete token failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
