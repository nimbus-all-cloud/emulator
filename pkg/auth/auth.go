// Package auth implements Nimbus authentication, directory lifecycle, RBAC,
// API tokens, OIDC, signed SAML login, and SCIM 2.0 provisioning.
//
// The standalone/source runtime remains OFF by default when NIMBUS_AUTH is
// unset and no settings.auth_enabled flag is stored. The official container
// sets NIMBUS_AUTH=1 so downloaded images present the dashboard login gate on
// first boot. Explicit false NIMBUS_AUTH values retain the local recovery path
// even when auth_enabled was persisted previously.
//
// Roles:
//   - admin:     everything (user/token administration included)
//   - developer: resources/pods/chaos read-write; no user admin; own tokens
//   - viewer:    read-only GET
//
// Principals authenticate with `Authorization: Bearer <token>` (API tokens
// `nim_<64 hex>`, stored SHA-256 hashed) or with the `nim_sess` session
// cookie (HMAC-signed, 12h). Passwords use Argon2id with a versioned envelope;
// legacy 0.x iterated-SHA-512 hashes are upgraded after successful login.
//
// When authentication is enabled, provider SDK calls require workspace-bound
// API tokens. X-Nimbus-Token keeps Nimbus credentials separate from SDK
// Authorization headers (including AWS SigV4). Authenticated dashboard calls
// may use their signed user session with the same workspace/RBAC checks. With
// authentication disabled, provider traffic remains open in the
// backward-compatible default workspace.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/hex"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

// Role names stored on auth_users and auth_tokens.
const (
	RoleAdmin     = "admin"
	RoleDeveloper = "developer"
	RoleViewer    = "viewer"

	// internalProxyTokenEnv is deliberately not a user-facing API token. The
	// container entrypoint creates a new random value for every process start
	// and gives it only to the bundled loopback-facing SDK proxy. It is accepted
	// by provider interceptors, never by the dashboard/admin API guard.
	internalProxyTokenEnv = "NIMBUS_INTERNAL_PROXY_TOKEN"
)

// roleRank orders roles by privilege; a caller may not grant a role above
// its own rank.
func roleRank(role string) int {
	switch role {
	case RoleAdmin:
		return 3
	case RoleDeveloper:
		return 2
	case RoleViewer:
		return 1
	default:
		return 0
	}
}

// validRole reports whether role is a known role name.
func validRole(role string) bool { return roleRank(role) > 0 }

// Principal is the authenticated caller attached to a request context.
type Principal struct {
	Kind          string   `json:"kind"` // "user" (password/OIDC session) or "token" (API token)
	Username      string   `json:"username"`
	Role          string   `json:"role"`
	Workspace     string   `json:"workspace,omitempty"` // token workspace label
	TokenID       string   `json:"token_id,omitempty"`
	TokenName     string   `json:"token_name,omitempty"`
	ServiceScopes []string `json:"service_scopes,omitempty"`
}

type ctxKey struct{}

// WithPrincipal returns a context carrying p.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	ctx = context.WithValue(ctx, ctxKey{}, p)
	if p != nil {
		ctx = workspacectx.WithIdentity(ctx, workspacectx.Identity{
			Principal: p.Username, Role: p.Role, Kind: p.Kind, TokenID: p.TokenID,
		})
	}
	return ctx
}

// PrincipalFrom extracts the principal Guard attached to the request, or nil.
func PrincipalFrom(r *http.Request) *Principal {
	p, _ := r.Context().Value(ctxKey{}).(*Principal)
	return p
}

// Service is the auth engine bound to a store. It is cheap to construct;
// caches (enabled flag, session secret, OIDC discovery/JWKS) are lazily
// filled and guarded by mu.
type Service struct {
	st  *db.Store
	log *slog.Logger

	mu           sync.Mutex
	enabledCache bool
	enabledAt    time.Time
	bootstrapped bool
	sessSecret   string

	httpClient *http.Client
	workspaces *workspaces.Manager
	throttle   *loginThrottle
	disc       *oidcDiscovery
	discAt     time.Time
	jwks       map[string]*rsa.PublicKey
	jwksAt     time.Time
	saml       *samlState
}

// NewService builds the auth engine for st. A nil logger falls back to
// slog.Default; a nil store makes Enabled() consult the environment only.
func NewService(st *db.Store, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{st: st, log: log, httpClient: http.DefaultClient, workspaces: workspaces.New(st), saml: &samlState{}, throttle: newLoginThrottle()}
}

// authEnvOverride reports an explicit NIMBUS_AUTH choice. Empty and unknown
// values defer to the runtime setting; recognized false values deliberately
// force local open mode even when auth_enabled was persisted previously. This
// gives operators a recovery path that does not require an authenticated API
// call before they can turn authentication off.
func authEnvOverride() (enabled, explicit bool) {
	value, present := os.LookupEnv("NIMBUS_AUTH")
	if !present {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	default:
		return false, false
	}
}

// Enabled reports whether auth is currently on. An explicit NIMBUS_AUTH
// true/false value wins; otherwise the settings table flag auth_enabled=true
// can toggle authentication at runtime through PUT /api/v1/settings. The
// settings lookup is cached for 1s.
func (s *Service) Enabled() bool {
	if enabled, explicit := authEnvOverride(); explicit {
		return enabled
	}
	if s.st == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.enabledAt) < time.Second {
		return s.enabledCache
	}
	v, ok := s.settingLocked("auth_enabled")
	s.enabledCache = ok && strings.Trim(strings.TrimSpace(v), `"`) == "true"
	s.enabledAt = time.Now()
	return s.enabledCache
}

// now returns wall time for security decisions and security-record metadata.
// Emulated workspace clocks never affect authentication or token expiry.
func now() time.Time { return time.Now().UTC() }

// randHex returns n random bytes hex-encoded (2n chars).
func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("auth: crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(b)
}

func newID() string { return randHex(12) }
