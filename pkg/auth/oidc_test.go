package auth_test

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// mockIdP is a minimal OIDC provider: discovery, authorize (immediate code
// redirect), token (signed id_token), JWKS (generated RSA key).
type mockIdP struct {
	srv   *httptest.Server
	key   *rsa.PrivateKey
	kid   string
	mu    sync.Mutex
	nonce string // captured from the /authorize redirect

	signingInput string // last signed input, for tamper tests
	goodSig      string
}

func newMockIdP(t *testing.T) *mockIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	m := &mockIdP{key: key, kid: "test-key-1"}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 m.srv.URL,
			"authorization_endpoint": m.srv.URL + "/authorize",
			"token_endpoint":         m.srv.URL + "/token",
			"jwks_uri":               m.srv.URL + "/jwks",
		})
	})
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		m.nonce = r.URL.Query().Get("nonce")
		m.mu.Unlock()
		q := url.Values{"code": {"mock-code-123"}, "state": {r.URL.Query().Get("state")}}
		http.Redirect(w, r, r.URL.Query().Get("redirect_uri")+"?"+q.Encode(), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil || r.Form.Get("code") != "mock-code-123" {
			http.Error(w, "bad code", http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		nonce := m.nonce
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"access_token": "mock-access",
			"token_type":   "Bearer",
			"id_token":     m.signIDToken(t, nonce),
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		pub := m.key.PublicKey
		e := pub.E
		eb := []byte{}
		for e > 0 {
			eb = append([]byte{byte(e)}, eb...)
			e >>= 8
		}
		json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]string{{
				"kty": "RSA", "kid": m.kid, "alg": "RS256", "use": "sig",
				"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(eb),
			}},
		})
	})
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockIdP) signIDToken(t *testing.T, nonce string) string {
	t.Helper()
	hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": m.kid, "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{
		"iss": m.srv.URL, "sub": "alice-123", "aud": "nimbus-test",
		"exp": time.Now().Add(10 * time.Minute).Unix(), "iat": time.Now().Unix(),
		"nonce": nonce, "preferred_username": "alice", "email": "alice@example.com", "name": "Alice A",
		"groups": []string{"platform-admins"},
	})
	input := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, m.key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign id_token: %v", err)
	}
	m.mu.Lock()
	m.signingInput = input
	m.goodSig = base64.RawURLEncoding.EncodeToString(sig)
	m.mu.Unlock()
	return input + "." + m.goodSig
}

func TestOIDCFlow(t *testing.T) {
	idp := newMockIdP(t)
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", adminPassword)
	t.Setenv("NIMBUS_OIDC_ISSUER", idp.srv.URL)
	t.Setenv("NIMBUS_OIDC_CLIENT_ID", "nimbus-test")
	t.Setenv("NIMBUS_OIDC_CLIENT_SECRET", "s3cret")
	base := bootApp(t)
	admin := newClient(t)
	login(t, admin, base, "admin", adminPassword)
	if status, body := do(t, admin, http.MethodPost, base+"/api/v1/identity/group-mappings", map[string]any{
		"provider": "oidc", "group_value": "platform-admins", "role": "admin",
	}, nil); status != http.StatusCreated {
		t.Fatalf("create OIDC group mapping: %d %v", status, body)
	}

	// REDIRECT_URL depends on the ephemeral app port; set before any OIDC
	// route is hit (read per request).
	t.Setenv("NIMBUS_OIDC_REDIRECT_URL", base+"/api/v1/auth/oidc/callback")

	c := newClient(t)

	// Config advertises SSO.
	st, cfg := do(t, c, "GET", base+"/api/v1/auth/config", nil, nil)
	if st != http.StatusOK || cfg["oidc_configured"] != true {
		t.Fatalf("config: %d %v", st, cfg)
	}

	// 1. Login redirect with state+nonce cookies.
	res, err := c.Get(base + "/api/v1/auth/oidc/login")
	if err != nil {
		t.Fatalf("oidc login: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("oidc login status: %d", res.StatusCode)
	}
	loc, err := url.Parse(res.Header.Get("Location"))
	if err != nil || !strings.HasPrefix(loc.String(), idp.srv.URL+"/authorize") {
		t.Fatalf("unexpected authorize redirect: %v", loc)
	}
	if loc.Query().Get("state") == "" || loc.Query().Get("nonce") == "" || loc.Query().Get("client_id") != "nimbus-test" {
		t.Fatalf("authorize query incomplete: %s", loc.RawQuery)
	}

	// 2. Hit the mock IdP authorize endpoint → redirect back with code.
	res, err = c.Get(loc.String())
	if err != nil {
		t.Fatalf("authorize: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("authorize status: %d", res.StatusCode)
	}
	cb := res.Header.Get("Location")
	if !strings.HasPrefix(cb, base+"/api/v1/auth/oidc/callback") {
		t.Fatalf("unexpected callback URL: %s", cb)
	}

	// 3. Callback: code exchange + id_token verify + session cookie.
	res, err = c.Get(cb)
	if err != nil {
		t.Fatalf("callback: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != "/dashboard" {
		t.Fatalf("callback: %d loc=%q", res.StatusCode, res.Header.Get("Location"))
	}

	// 4. Session works; user auto-created as developer.
	st, me := do(t, c, "GET", base+"/api/v1/auth/me", nil, nil)
	if st != http.StatusOK {
		t.Fatalf("me after oidc: %d %v", st, me)
	}
	user := me["user"].(map[string]any)
	if user["username"] != "alice" || user["role"] != "developer" || user["oidc"] != true {
		t.Fatalf("unexpected oidc user: %v", user)
	}
	if me["principal"].(map[string]any)["role"] != "admin" {
		t.Fatalf("OIDC external group role was not applied: %v", me["principal"])
	}

	// 5. Second login maps to the SAME user (no duplicate).
	c2 := newClient(t)
	res, err = c2.Get(base + "/api/v1/auth/oidc/login")
	if err != nil {
		t.Fatalf("oidc login 2: %v", err)
	}
	res.Body.Close()
	res, err = c2.Get(res.Header.Get("Location"))
	if err != nil {
		t.Fatalf("authorize 2: %v", err)
	}
	res.Body.Close()
	res, err = c2.Get(res.Header.Get("Location"))
	if err != nil {
		t.Fatalf("callback 2: %v", err)
	}
	res.Body.Close()
	st, me2 := do(t, c2, "GET", base+"/api/v1/auth/me", nil, nil)
	if st != http.StatusOK || me2["user"].(map[string]any)["username"] != "alice" {
		t.Fatalf("second oidc login: %d %v", st, me2)
	}

	// Admin sees exactly 2 users (bootstrap admin + alice).
	st, users := do(t, admin, "GET", base+"/api/v1/users", nil, nil)
	if st != http.StatusOK || len(users["users"].([]any)) != 2 {
		t.Fatalf("users after oidc: %d %v", st, users)
	}
}

func TestOIDCCallbackRejections(t *testing.T) {
	idp := newMockIdP(t)
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", adminPassword)
	t.Setenv("NIMBUS_OIDC_ISSUER", idp.srv.URL)
	t.Setenv("NIMBUS_OIDC_CLIENT_ID", "nimbus-test")
	t.Setenv("NIMBUS_OIDC_CLIENT_SECRET", "s3cret")
	base := bootApp(t)
	t.Setenv("NIMBUS_OIDC_REDIRECT_URL", base+"/api/v1/auth/oidc/callback")

	c := newClient(t)

	// No state cookie → 400.
	if st, _ := do(t, c, "GET", base+"/api/v1/auth/oidc/callback?state=x&code=y", nil, nil); st != http.StatusBadRequest {
		t.Fatalf("callback without state cookie: %d, want 400", st)
	}

	// Mismatched state → 400.
	res, err := c.Get(base + "/api/v1/auth/oidc/login")
	if err != nil {
		t.Fatalf("oidc login: %v", err)
	}
	res.Body.Close()
	if st, _ := do(t, c, "GET", base+"/api/v1/auth/oidc/callback?state=forged&code=mock-code-123", nil, nil); st != http.StatusBadRequest {
		t.Fatalf("callback with forged state: %d, want 400", st)
	}

	// IdP error passthrough → 502.
	if st, _ := do(t, c, "GET", base+"/api/v1/auth/oidc/callback?error=access_denied&state=forged", nil, nil); st != http.StatusBadGateway {
		t.Fatalf("callback with IdP error: %d, want 502", st)
	}
	fmt.Println("rejections ok")
}

func TestOIDCUnconfigured(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", adminPassword)
	base := bootApp(t)
	c := newClient(t)
	if st, _ := do(t, c, "GET", base+"/api/v1/auth/oidc/login", nil, nil); st != http.StatusNotFound {
		t.Fatalf("oidc login unconfigured: %d, want 404", st)
	}
	st, cfg := do(t, c, "GET", base+"/api/v1/auth/config", nil, nil)
	if st != http.StatusOK || cfg["oidc_configured"] != false {
		t.Fatalf("config: %d %v", st, cfg)
	}
}
