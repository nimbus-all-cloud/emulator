package auth_test

// Full-stack auth tests: boot a real app.App over httptest-style ephemeral
// listeners with NIMBUS_AUTH=1 and exercise the RBAC matrix, the token
// lifecycle, the OIDC flow against a mock IdP, and the disabled default.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/app"
	"github.com/nimbus-all-cloud/emulator/pkg/auth"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

// bootApp starts an ephemeral Nimbus app and returns its base URL.
func bootApp(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	a, err := app.New(app.Options{
		Gateway: gateway.Config{Port: fmt.Sprintf("%d", l.Addr().(*net.TCPAddr).Port), DefaultRegion: "us-east-1"},
		DB:      db.Config{SQLitePath: filepath.Join(t.TempDir(), "nimbus.db")},
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	go func() { _ = a.ListenAndServe(l) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = a.Shutdown(ctx)
	})
	base := "http://" + l.Addr().String()
	// Wait for health.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if res, err := http.Get(base + "/api/v1/health"); err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return base
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("app did not become healthy")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}
	return &http.Client{
		Jar:     jar,
		Timeout: 15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// do performs one JSON request and returns status + decoded body.
func do(t *testing.T, c *http.Client, method, url string, body any, headers map[string]string) (int, map[string]any) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = strings.NewReader(string(b))
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer res.Body.Close()
	var out map[string]any
	raw, _ := io.ReadAll(res.Body)
	if len(raw) > 0 && json.Unmarshal(raw, &out) != nil {
		out = map[string]any{"_raw": string(raw)}
	}
	return res.StatusCode, out
}

func bearer(tok string) map[string]string { return map[string]string{"Authorization": "Bearer " + tok} }

func defaultWorkspace() map[string]string {
	return map[string]string{"X-Nimbus-Workspace": "default"}
}

func login(t *testing.T, c *http.Client, base, user, pass string) {
	t.Helper()
	st, body := do(t, c, "POST", base+"/api/v1/auth/login", map[string]string{"username": user, "password": pass}, nil)
	if st != http.StatusOK {
		t.Fatalf("login %s: status %d body %v", user, st, body)
	}
}

const adminPassword = "test-admin-password-1"

func TestRBACMatrix(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", adminPassword)
	base := bootApp(t)

	anon := newClient(t)

	// Unauthenticated: admin API closed, health + auth config open.
	if st, _ := do(t, anon, "GET", base+"/api/v1/resources", nil, nil); st != http.StatusUnauthorized {
		t.Fatalf("anon GET /resources: %d, want 401", st)
	}
	if st, _ := do(t, anon, "GET", base+"/api/v1/health", nil, nil); st != http.StatusOK {
		t.Fatalf("anon GET /health: %d, want 200", st)
	}
	st, cfg := do(t, anon, "GET", base+"/api/v1/auth/config", nil, nil)
	if st != http.StatusOK || cfg["auth_enabled"] != true {
		t.Fatalf("GET /auth/config: %d %v", st, cfg)
	}
	if st, _ := do(t, anon, "GET", base+"/api/v1/users", nil, nil); st != http.StatusUnauthorized {
		t.Fatalf("anon GET /users: %d, want 401", st)
	}

	// Bootstrap admin: wrong password rejected, right password accepted.
	if st, _ := do(t, anon, "POST", base+"/api/v1/auth/login", map[string]string{"username": "admin", "password": "wrong"}, nil); st != http.StatusUnauthorized {
		t.Fatalf("bad login: %d, want 401", st)
	}
	admin := newClient(t)
	login(t, admin, base, "admin", adminPassword)

	// /auth/me reflects the session.
	st, me := do(t, admin, "GET", base+"/api/v1/auth/me", nil, nil)
	if st != http.StatusOK || me["user"].(map[string]any)["username"] != "admin" {
		t.Fatalf("GET /auth/me: %d %v", st, me)
	}

	// Admin creates a viewer and a developer.
	mkUser := func(c *http.Client, username, role string) int {
		st, body := do(t, c, "POST", base+"/api/v1/users",
			map[string]string{"username": username, "role": role, "password": "password-" + username + "-123"}, nil)
		if st != http.StatusCreated {
			t.Fatalf("create %s: %d %v", username, st, body)
		}
		return st
	}
	mkUser(admin, "vie", auth.RoleViewer)
	mkUser(admin, "dev", auth.RoleDeveloper)

	viewer := newClient(t)
	login(t, viewer, base, "vie", "password-vie-123")
	dev := newClient(t)
	login(t, dev, base, "dev", "password-dev-123")

	// viewer: read-only.
	if st, _ := do(t, viewer, "GET", base+"/api/v1/resources", nil, defaultWorkspace()); st != http.StatusOK {
		t.Fatalf("viewer GET /resources: %d, want 200", st)
	}
	if st, _ := do(t, viewer, "POST", base+"/api/v1/services/aws/s3/toggle", map[string]any{}, defaultWorkspace()); st != http.StatusForbidden {
		t.Fatalf("viewer POST toggle: %d, want 403", st)
	}
	if st, _ := do(t, viewer, "GET", base+"/api/v1/users", nil, nil); st != http.StatusForbidden {
		t.Fatalf("viewer GET /users: %d, want 403", st)
	}
	if st, _ := do(t, viewer, "POST", base+"/api/v1/tokens", map[string]string{"name": "x"}, nil); st != http.StatusForbidden {
		t.Fatalf("viewer POST /tokens: %d, want 403", st)
	}
	if st, _ := do(t, viewer, "PUT", base+"/aws/viewer-cannot-create", nil, defaultWorkspace()); st != http.StatusForbidden {
		t.Fatalf("viewer provider mutation: %d, want 403", st)
	}

	// developer: read-write resources, no user admin.
	if st, _ := do(t, dev, "POST", base+"/api/v1/services/aws/s3/toggle", map[string]any{}, defaultWorkspace()); st != http.StatusOK {
		t.Fatalf("developer POST toggle: %d, want 200", st)
	}
	if st, _ := do(t, dev, "GET", base+"/api/v1/users", nil, nil); st != http.StatusForbidden {
		t.Fatalf("developer GET /users: %d, want 403", st)
	}

	// admin: everything.
	if st, body := do(t, admin, "GET", base+"/api/v1/users", nil, nil); st != http.StatusOK {
		t.Fatalf("admin GET /users: %d %v", st, body)
	} else if n := len(body["users"].([]any)); n != 3 {
		t.Fatalf("admin GET /users: %d users, want 3", n)
	}
	if st, _ := do(t, admin, "POST", base+"/api/v1/workspaces",
		map[string]any{"name": "invalid-owner", "owner": "missing-user"}, nil); st != http.StatusBadRequest {
		t.Fatalf("workspace with unknown owner: %d, want 400", st)
	}
	if st, body := do(t, admin, "POST", base+"/api/v1/workspaces",
		map[string]any{"name": "ws-dev", "display_name": "Developer", "owner": "dev"}, nil); st != http.StatusCreated {
		t.Fatalf("admin POST /workspaces: %d %v", st, body)
	}
	if st, _ := do(t, admin, "PUT", base+"/api/v1/workspaces/ws-dev/members/missing-user",
		map[string]any{"role": "viewer"}, nil); st != http.StatusBadRequest {
		t.Fatalf("unknown workspace member: %d, want 400", st)
	}
	if st, body := do(t, dev, "PUT", base+"/api/v1/workspaces/ws-dev/members/vie",
		map[string]any{"role": "viewer"}, nil); st != http.StatusNoContent {
		t.Fatalf("workspace owner PUT member: %d %v", st, body)
	}
	if st, _ := do(t, dev, "PUT", base+"/api/v1/workspaces/ws-dev/services/aws/not-real",
		map[string]any{"enabled": false}, nil); st != http.StatusBadRequest {
		t.Fatalf("unknown workspace service: %d, want 400", st)
	}

	// --- token lifecycle through the API ---
	// Developer cannot mint an admin token (no privilege escalation).
	if st, _ := do(t, dev, "POST", base+"/api/v1/tokens", map[string]any{"name": "escalate", "role": "admin"}, nil); st != http.StatusForbidden {
		t.Fatalf("developer admin-token: %d, want 403", st)
	}
	st, created := do(t, dev, "POST", base+"/api/v1/tokens",
		map[string]any{"name": "ci", "role": "developer", "workspace": "ws-dev", "expires_in_s": 3600}, nil)
	if st != http.StatusCreated {
		t.Fatalf("developer POST /tokens: %d %v", st, created)
	}
	plain, _ := created["plaintext"].(string)
	if !strings.HasPrefix(plain, "nim_") {
		t.Fatalf("plaintext token missing or malformed: %v", created)
	}
	devTokenID := created["token"].(map[string]any)["id"].(string)

	// The token works as a Bearer credential with developer rights.
	if st, _ := do(t, anon, "GET", base+"/api/v1/resources", nil, bearer(plain)); st != http.StatusOK {
		t.Fatalf("token GET /resources: %d, want 200", st)
	}
	if st, _ := do(t, anon, "GET", base+"/api/v1/users", nil, bearer(plain)); st != http.StatusForbidden {
		t.Fatalf("token GET /users: %d, want 403", st)
	}
	if st, body := do(t, dev, "PUT", base+"/api/v1/workspaces/ws-dev/services/aws/s3",
		map[string]any{"enabled": false}, nil); st != http.StatusNoContent {
		t.Fatalf("workspace owner disable S3: %d %v", st, body)
	}
	if st, _ := do(t, anon, "PUT", base+"/aws/workspace-denied-bucket", nil, bearer(plain)); st != http.StatusForbidden {
		t.Fatalf("disabled workspace service provider call: %d, want 403", st)
	}
	if st, body := do(t, dev, "PUT", base+"/api/v1/workspaces/ws-dev/services/aws/s3",
		map[string]any{"enabled": true}, nil); st != http.StatusNoContent {
		t.Fatalf("workspace owner enable S3: %d %v", st, body)
	}
	if st, _ := do(t, anon, "PUT", base+"/aws/workspace-allowed-bucket", nil, bearer(plain)); st != http.StatusOK {
		t.Fatalf("enabled workspace service provider call: %d, want 200", st)
	}

	// Non-admin token listing is self-scoped.
	st, list := do(t, dev, "GET", base+"/api/v1/tokens", nil, nil)
	if st != http.StatusOK || len(list["tokens"].([]any)) != 1 {
		t.Fatalf("developer GET /tokens: %d %v", st, list)
	}
	if st, _ := do(t, dev, "DELETE", base+"/api/v1/tokens/"+devTokenID, nil, nil); st != http.StatusNoContent {
		t.Fatalf("developer DELETE own token: %d, want 204", st)
	}
	if st, _ := do(t, anon, "GET", base+"/api/v1/resources", nil, bearer(plain)); st != http.StatusUnauthorized {
		t.Fatalf("revoked token GET /resources: %d, want 401", st)
	}

	// Admin token + cross-owner delete protection.
	st, admTok := do(t, admin, "POST", base+"/api/v1/tokens", map[string]any{"name": "adm", "role": "admin"}, nil)
	if st != http.StatusCreated {
		t.Fatalf("admin POST /tokens: %d %v", st, admTok)
	}
	admID := admTok["token"].(map[string]any)["id"].(string)
	if st, _ := do(t, dev, "DELETE", base+"/api/v1/tokens/"+admID, nil, nil); st != http.StatusForbidden {
		t.Fatalf("developer DELETE admin token: %d, want 403", st)
	}
	if st, _ := do(t, admin, "DELETE", base+"/api/v1/tokens/"+admID, nil, nil); st != http.StatusNoContent {
		t.Fatalf("admin DELETE token: %d, want 204", st)
	}

	// Provider calls are protected whenever auth is enabled; SDK signatures
	// remain untouched because Nimbus credentials use X-Nimbus-Token.
	if st, _ := do(t, anon, "PUT", base+"/aws/rbac-bucket", nil, nil); st != http.StatusUnauthorized {
		t.Fatalf("provider call without token: %d, want 401", st)
	}

	// Logout clears the cookie.
	if st, _ := do(t, admin, "POST", base+"/api/v1/auth/logout", nil, nil); st != http.StatusOK {
		t.Fatalf("logout: %d", st)
	}
	if st, _ := do(t, admin, "GET", base+"/api/v1/auth/me", nil, nil); st != http.StatusUnauthorized {
		t.Fatalf("me after logout: %d, want 401", st)
	}
}

func TestProviderInterceptorRequiresNimbusTokenWhenAuthEnabled(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", adminPassword)
	base := bootApp(t)

	anon := newClient(t)
	if st, _ := do(t, anon, "PUT", base+"/aws/prov-bucket", nil, nil); st != http.StatusUnauthorized {
		t.Fatalf("provider call without token: %d, want 401", st)
	}

	admin := newClient(t)
	login(t, admin, base, "admin", adminPassword)
	st, body := do(t, admin, "POST", base+"/api/v1/tokens", map[string]any{"name": "ci", "role": "developer"}, nil)
	if st != http.StatusCreated {
		t.Fatalf("create token: %d %v", st, body)
	}
	plain := body["plaintext"].(string)
	if st, _ := do(t, anon, "PUT", base+"/aws/prov-bucket", nil, bearer(plain)); st == http.StatusUnauthorized {
		t.Fatalf("provider call with token rejected: %d", st)
	}
}

func TestDashboardSessionCreatesResourcesAcrossProviders(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", adminPassword)
	base := bootApp(t)

	passwordClient := newClient(t)
	statusCode, loginBody := do(t, passwordClient, http.MethodPost, base+"/api/v1/auth/login",
		map[string]string{"username": "admin", "password": adminPassword}, nil)
	if statusCode != http.StatusOK {
		t.Fatalf("dashboard login: status=%d body=%v", statusCode, loginBody)
	}
	session, _ := loginBody["session"].(string)
	if session == "" {
		t.Fatalf("dashboard login returned no session: %v", loginBody)
	}
	bearerSession := bearer(session)
	bearerSession["X-Nimbus-Workspace"] = "default"

	assertCreated := func(provider string, status int, body map[string]any) {
		t.Helper()
		if status < http.StatusOK || status >= http.StatusMultipleChoices {
			t.Fatalf("%s dashboard create: status=%d body=%v", provider, status, body)
		}
	}

	// Password login stores this same token in localStorage. AWS and GCP prove
	// that the dashboard's Bearer session is accepted by provider routes.
	statusCode, body := do(t, newClient(t), http.MethodPut,
		base+"/aws/dashboard-session-bucket", nil, bearerSession)
	assertCreated("aws", statusCode, body)
	statusCode, body = do(t, newClient(t), http.MethodPost,
		base+"/gcp/storage/v1/b?project=nimbus-project",
		map[string]any{"name": "dashboard-session-gcs", "location": "us-east1"}, bearerSession)
	assertCreated("gcp", statusCode, body)

	// OIDC/SAML callbacks use the HttpOnly session cookie without exposing the
	// signed value to JavaScript, so cookie-authenticated provider calls remain
	// a supported dashboard path too.
	statusCode, body = do(t, passwordClient, http.MethodPut,
		base+"/azure/dashboard-session-container?restype=container", nil, defaultWorkspace())
	assertCreated("azure", statusCode, body)

	statusCode, resources := do(t, newClient(t), http.MethodGet,
		base+"/api/v1/resources", nil, bearerSession)
	if statusCode != http.StatusOK {
		t.Fatalf("list dashboard-created resources: status=%d body=%v", statusCode, resources)
	}
	seen := map[string]bool{}
	for _, raw := range resources["resources"].([]any) {
		resource := raw.(map[string]any)
		seen[resource["provider"].(string)] = true
	}
	for _, provider := range []string{"aws", "azure", "gcp"} {
		if !seen[provider] {
			t.Errorf("dashboard session did not create a %s resource: %v", provider, resources)
		}
	}

	// An explicitly supplied bad SDK token must not silently fall back to the
	// valid browser cookie.
	invalidSDKToken := defaultWorkspace()
	invalidSDKToken["X-Nimbus-Token"] = "nim_invalid"
	if status, _ := do(t, passwordClient, http.MethodPut,
		base+"/aws/must-not-use-cookie", nil, invalidSDKToken); status != http.StatusUnauthorized {
		t.Fatalf("invalid explicit SDK token fell back to session cookie: status=%d", status)
	}
}

func TestEmbeddedDockerProxyCredentialAuthenticatesOnlyProviderCalls(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", adminPassword)
	t.Setenv("NIMBUS_INTERNAL_PROXY_TOKEN", "nim_internal_full_stack_0123456789abcdef0123456789abcdef")
	t.Setenv("NIMBUS_PROXY_WORKSPACE", "default")
	base := bootApp(t)
	c := newClient(t)
	if st, _ := do(t, c, "GET", base+"/", nil, nil); st != http.StatusTemporaryRedirect {
		t.Fatalf("ordinary dashboard root: status=%d, want 307", st)
	}

	providerHeaders := map[string]string{
		"X-Nimbus-Token":     "nim_internal_full_stack_0123456789abcdef0123456789abcdef",
		"X-Nimbus-Workspace": "default",
		"Authorization":      "AWS4-HMAC-SHA256 Credential=nimbus/20260903/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=dummy",
	}
	if st, body := do(t, c, "PUT", base+"/aws/embedded-proxy-bucket", nil, providerHeaders); st != http.StatusOK {
		t.Fatalf("embedded proxy provider call: status=%d body=%v", st, body)
	}
	// The S3 ListBuckets operation uses GET /, which is also the browser-facing
	// dashboard redirect path. A signed provider request must still reach S3.
	if st, body := do(t, c, "GET", base+"/", nil, providerHeaders); st != http.StatusOK {
		t.Fatalf("embedded proxy S3 root call: status=%d body=%v", st, body)
	} else if raw, _ := body["_raw"].(string); !strings.Contains(raw, "embedded-proxy-bucket") {
		t.Fatalf("embedded proxy S3 root response omitted bucket: %v", body)
	}

	adminHeaders := bearer("nim_internal_full_stack_0123456789abcdef0123456789abcdef")
	adminHeaders["X-Nimbus-Workspace"] = "default"
	if st, _ := do(t, c, "GET", base+"/api/v1/resources", nil, adminHeaders); st != http.StatusUnauthorized {
		t.Fatalf("embedded proxy credential authenticated admin API: %d, want 401", st)
	}
}

func TestAuthDisabledByDefault(t *testing.T) {
	// No NIMBUS_AUTH env, no settings flag: today's fully open behavior.
	base := bootApp(t)
	c := newClient(t)

	if st, _ := do(t, c, "GET", base+"/api/v1/resources", nil, nil); st != http.StatusOK {
		t.Fatalf("open GET /resources: %d, want 200", st)
	}
	if st, _ := do(t, c, "POST", base+"/api/v1/services/aws/s3/toggle", map[string]any{}, nil); st != http.StatusOK {
		t.Fatalf("open POST toggle: %d, want 200", st)
	}
	// Auth routes 404 while disabled.
	for _, p := range []struct{ m, p string }{
		{"GET", "/api/v1/users"}, {"POST", "/api/v1/tokens"}, {"GET", "/api/v1/tokens"},
		{"POST", "/api/v1/auth/login"}, {"GET", "/api/v1/auth/me"},
		{"GET", "/api/v1/auth/oidc/login"},
	} {
		if st, _ := do(t, c, p.m, base+p.p, nil, nil); st != http.StatusNotFound {
			t.Fatalf("%s %s while disabled: %d, want 404", p.m, p.p, st)
		}
	}
	// Config stays public and reports disabled.
	st, cfg := do(t, c, "GET", base+"/api/v1/auth/config", nil, nil)
	if st != http.StatusOK || cfg["auth_enabled"] != false {
		t.Fatalf("GET /auth/config: %d %v", st, cfg)
	}
	// Provider calls open.
	if st, _ := do(t, c, "PUT", base+"/aws/open-bucket", nil, nil); st == http.StatusUnauthorized {
		t.Fatalf("provider call should be open: %d", st)
	}
}

func TestAuthEnabledViaSettings(t *testing.T) {
	// Runtime enable via PUT /api/v1/settings (no env var) + lazy bootstrap.
	base := bootApp(t)
	c := newClient(t)
	if st, _ := do(t, c, "GET", base+"/api/v1/resources", nil, nil); st != http.StatusOK {
		t.Fatalf("pre-enable GET /resources: %d, want 200", st)
	}
	if st, _ := do(t, c, "PUT", base+"/api/v1/settings", map[string]any{"auth_enabled": true}, nil); st != http.StatusOK {
		t.Fatalf("enable auth via settings: %d", st)
	}
	// The guard polls settings (1s cache) — wait until enforcement kicks in.
	deadline := time.Now().Add(3 * time.Second)
	for {
		if st, _ := do(t, c, "GET", base+"/api/v1/resources", nil, nil); st == http.StatusUnauthorized {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("auth did not engage after settings toggle")
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Bootstrap created the admin user (random password — login must fail
	// cleanly, not error).
	if st, _ := do(t, c, "POST", base+"/api/v1/auth/login", map[string]string{"username": "admin", "password": "nope"}, nil); st != http.StatusUnauthorized {
		t.Fatalf("login after settings bootstrap: %d, want 401", st)
	}
}

func TestExplicitAuthOffOverridesPersistedSetting(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "")
	base := bootApp(t)
	c := newClient(t)

	if st, _ := do(t, c, "PUT", base+"/api/v1/settings", map[string]any{"auth_enabled": true}, nil); st != http.StatusOK {
		t.Fatalf("enable auth via settings: %d", st)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if st, _ := do(t, c, "GET", base+"/api/v1/resources", nil, nil); st == http.StatusUnauthorized {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("persisted auth setting did not engage")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Operators must be able to recover a local deployment even when the
	// persisted setting is on and they do not have a usable session/token.
	t.Setenv("NIMBUS_AUTH", "0")
	if st, cfg := do(t, c, "GET", base+"/api/v1/auth/config", nil, nil); st != http.StatusOK || cfg["auth_enabled"] != false {
		t.Fatalf("explicit auth off config: status=%d body=%v", st, cfg)
	}
	if st, _ := do(t, c, "PUT", base+"/aws/recovered-open-bucket", nil, nil); st == http.StatusUnauthorized {
		t.Fatalf("provider call remained authenticated after NIMBUS_AUTH=0: %d", st)
	}
}
