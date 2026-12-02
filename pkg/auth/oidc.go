package auth

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// OIDC single sign-on: authorization-code flow implemented with the standard
// library only (SPEC-PHASE2 §1). Configured exclusively via environment:
//
//	NIMBUS_OIDC_ISSUER        — e.g. https://idp.example.com (discovery base)
//	NIMBUS_OIDC_CLIENT_ID
//	NIMBUS_OIDC_CLIENT_SECRET
//	NIMBUS_OIDC_REDIRECT_URL  — e.g. https://nimbus.local/api/v1/auth/oidc/callback
//
// GET /api/v1/auth/oidc/login    → 302 to the IdP with state+nonce cookies.
// GET /api/v1/auth/oidc/callback → code exchange, id_token verified (RS256 via
// JWKS; iss/aud/exp/nonce checked), user mapped by `sub` (auto-created as
// developer), nim_sess session cookie set, 302 to /dashboard.

// OIDCConfig holds the env-provided IdP client configuration.
type OIDCConfig struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURL  string
}

// OIDCConfigFromEnv reads NIMBUS_OIDC_*; ok=false when issuer or client ID
// is missing (SSO button hidden, oidc routes 404).
func OIDCConfigFromEnv() (OIDCConfig, bool) {
	cfg := OIDCConfig{
		Issuer:       strings.TrimRight(strings.TrimSpace(os.Getenv("NIMBUS_OIDC_ISSUER")), "/"),
		ClientID:     strings.TrimSpace(os.Getenv("NIMBUS_OIDC_CLIENT_ID")),
		ClientSecret: strings.TrimSpace(os.Getenv("NIMBUS_OIDC_CLIENT_SECRET")),
		RedirectURL:  strings.TrimSpace(os.Getenv("NIMBUS_OIDC_REDIRECT_URL")),
	}
	return cfg, cfg.Issuer != "" && cfg.ClientID != ""
}

const (
	oidcStateCookie = "nim_oidc_state"
	oidcNonceCookie = "nim_oidc_nonce"
)

type oidcDiscovery struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSUri               string `json:"jwks_uri"`
}

// oidcConfigured reports whether SSO is available.
func (s *Service) oidcConfigured() (OIDCConfig, bool) { return OIDCConfigFromEnv() }

// discover fetches and caches (5 min) the IdP's openid-configuration.
func (s *Service) discover(cfg OIDCConfig) (*oidcDiscovery, error) {
	s.mu.Lock()
	if s.disc != nil && time.Since(s.discAt) < 5*time.Minute {
		d := s.disc
		s.mu.Unlock()
		return d, nil
	}
	s.mu.Unlock()

	res, err := s.httpClient.Get(cfg.Issuer + "/.well-known/openid-configuration")
	if err != nil {
		return nil, fmt.Errorf("oidc discovery: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oidc discovery: status %d", res.StatusCode)
	}
	var d oidcDiscovery
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&d); err != nil {
		return nil, fmt.Errorf("oidc discovery: decode: %w", err)
	}
	if d.AuthorizationEndpoint == "" || d.TokenEndpoint == "" || d.JWKSUri == "" {
		return nil, fmt.Errorf("oidc discovery: incomplete document")
	}
	s.mu.Lock()
	s.disc, s.discAt = &d, time.Now()
	s.mu.Unlock()
	return &d, nil
}

// oidcLogin serves GET /auth/oidc/login: sets state+nonce cookies and
// redirects to the IdP authorization endpoint.
func (h *handlers) oidcLogin(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	cfg, ok := h.s.oidcConfigured()
	if !ok {
		writeError(w, http.StatusNotFound, "OIDC is not configured")
		return
	}
	disc, err := h.s.discover(cfg)
	if err != nil {
		h.s.log.Warn("auth: oidc discovery", "err", err)
		writeError(w, http.StatusBadGateway, "OIDC discovery failed")
		return
	}
	state, nonce := randHex(16), randHex(16)
	for _, c := range [][2]string{{oidcStateCookie, state}, {oidcNonceCookie, nonce}} {
		http.SetCookie(w, &http.Cookie{
			Name: c[0], Value: c[1], Path: "/api/v1/auth/oidc",
			HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 600,
		})
	}
	q := url.Values{
		"client_id":     {cfg.ClientID},
		"redirect_uri":  {cfg.RedirectURL},
		"response_type": {"code"},
		"scope":         {"openid"},
		"state":         {state},
		"nonce":         {nonce},
	}
	sep := "?"
	if strings.Contains(disc.AuthorizationEndpoint, "?") {
		sep = "&"
	}
	http.Redirect(w, r, disc.AuthorizationEndpoint+sep+q.Encode(), http.StatusFound)
}

// oidcCallback serves GET /auth/oidc/callback: validates state, exchanges the
// code, verifies the id_token, maps/creates the user, sets nim_sess.
func (h *handlers) oidcCallback(w http.ResponseWriter, r *http.Request) {
	if h.enabled404(w) {
		return
	}
	cfg, ok := h.s.oidcConfigured()
	if !ok {
		writeError(w, http.StatusNotFound, "OIDC is not configured")
		return
	}
	fail := func(status int, msg string) {
		h.s.log.Warn("auth: oidc callback rejected", "reason", msg)
		writeError(w, status, msg)
	}

	if e := r.URL.Query().Get("error"); e != "" {
		fail(http.StatusBadGateway, "IdP error: "+e)
		return
	}
	stateCookie, err := r.Cookie(oidcStateCookie)
	if err != nil || stateCookie.Value == "" || stateCookie.Value != r.URL.Query().Get("state") {
		fail(http.StatusBadRequest, "invalid OIDC state")
		return
	}
	nonceCookie, err := r.Cookie(oidcNonceCookie)
	if err != nil || nonceCookie.Value == "" {
		fail(http.StatusBadRequest, "missing OIDC nonce")
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		fail(http.StatusBadRequest, "missing authorization code")
		return
	}
	disc, err := h.s.discover(cfg)
	if err != nil {
		fail(http.StatusBadGateway, "OIDC discovery failed")
		return
	}
	idToken, err := h.s.exchangeCode(cfg, disc, code)
	if err != nil {
		fail(http.StatusBadGateway, "code exchange failed")
		return
	}
	claims, err := h.s.verifyIDToken(cfg, disc, idToken, nonceCookie.Value)
	if err != nil {
		fail(http.StatusUnauthorized, "id_token verification failed")
		return
	}

	// Map to a user by sub; auto-create as developer on first login.
	u, err := h.s.UserByOIDCSub(claims.Sub)
	if err != nil {
		fail(http.StatusInternalServerError, "user lookup failed")
		return
	}
	if u == nil {
		username := claims.preferredUsername()
		if username == "" {
			username = "oidc-" + randHex(6)
		}
		username = h.s.uniqueUsername(username)
		u, err = h.s.CreateUser(username, claims.displayName(), RoleDeveloper, "", claims.Sub)
		if err != nil {
			h.s.log.Warn("auth: oidc auto-create user", "err", err)
			fail(http.StatusInternalServerError, "user creation failed")
			return
		}
		h.s.log.Info("auth: oidc auto-created user", "username", u.Username, "sub", claims.Sub)
	}
	if !u.Active {
		fail(http.StatusForbidden, "user is deactivated")
		return
	}
	if err := h.s.LinkExternalIdentity(u.ID, "oidc", claims.Sub); err != nil {
		fail(http.StatusConflict, "OIDC subject mapping failed")
		return
	}
	if err := h.s.ReplaceExternalGroups(u.ID, "oidc", claims.groupValues()); err != nil {
		h.s.log.Warn("auth: reconcile OIDC groups", "username", u.Username, "err", err)
		fail(http.StatusInternalServerError, "OIDC group mapping failed")
		return
	}

	sess := h.s.mintSession(u.Username)
	setSessionCookie(w, sess, sessionTTL)
	// One-shot state cookies are consumed.
	for _, name := range []string{oidcStateCookie, oidcNonceCookie} {
		http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/api/v1/auth/oidc", MaxAge: -1})
	}
	http.Redirect(w, r, "/dashboard", http.StatusFound)
}

// uniqueUsername appends -<rand> until the username is free.
func (s *Service) uniqueUsername(base string) string {
	base = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 32
		default:
			return '-'
		}
	}, base)
	if base == "" {
		base = "user"
	}
	name := base
	for i := 0; i < 8; i++ {
		if u, err := s.userByUsername(name); err == nil && u == nil {
			return name
		}
		name = base + "-" + randHex(3)
	}
	return base + "-" + randHex(6)
}

// exchangeCode trades the authorization code for tokens at the token endpoint.
func (s *Service) exchangeCode(cfg OIDCConfig, disc *oidcDiscovery, code string) (string, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {cfg.RedirectURL},
		"client_id":     {cfg.ClientID},
		"client_secret": {cfg.ClientSecret},
	}
	req, err := http.NewRequest(http.MethodPost, disc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := s.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint status %d", res.StatusCode)
	}
	var tok struct {
		IDToken string `json:"id_token"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&tok); err != nil {
		return "", err
	}
	if tok.IDToken == "" {
		return "", fmt.Errorf("token response has no id_token")
	}
	return tok.IDToken, nil
}

// oidcClaims are the id_token claims Nimbus consumes.
type oidcClaims struct {
	Issuer            string `json:"iss"`
	Sub               string `json:"sub"`
	Expiry            int64  `json:"exp"`
	Nonce             string `json:"nonce"`
	PreferredUsername string `json:"preferred_username"`
	Email             string `json:"email"`
	Name              string `json:"name"`
	Aud               any    `json:"aud"` // string or []string
	Groups            any    `json:"groups"`
}

func (c *oidcClaims) groupValues() []string {
	groups := []string{}
	switch values := c.Groups.(type) {
	case string:
		groups = append(groups, values)
	case []any:
		for _, value := range values {
			if group, ok := value.(string); ok {
				groups = append(groups, group)
			}
		}
	}
	return groups
}

func (c *oidcClaims) preferredUsername() string {
	if c.PreferredUsername != "" {
		return c.PreferredUsername
	}
	if c.Email != "" {
		if i := strings.IndexByte(c.Email, '@'); i > 0 {
			return c.Email[:i]
		}
		return c.Email
	}
	return ""
}

func (c *oidcClaims) displayName() string {
	if c.Name != "" {
		return c.Name
	}
	return c.preferredUsername()
}

func (c *oidcClaims) audienceContains(clientID string) bool {
	switch a := c.Aud.(type) {
	case string:
		return a == clientID
	case []any:
		for _, v := range a {
			if s, ok := v.(string); ok && s == clientID {
				return true
			}
		}
	}
	return false
}

// verifyIDToken validates a compact JWS (RS256 only) against the IdP JWKS and
// checks iss/aud/exp/nonce.
func (s *Service) verifyIDToken(cfg OIDCConfig, disc *oidcDiscovery, tok, wantNonce string) (*oidcClaims, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("malformed JWT")
	}
	hdrRaw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("decode header: %w", err)
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(hdrRaw, &hdr); err != nil {
		return nil, fmt.Errorf("parse header: %w", err)
	}
	if hdr.Alg != "RS256" {
		return nil, fmt.Errorf("unsupported alg %q (RS256 only)", hdr.Alg)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("decode signature: %w", err)
	}
	key, err := s.jwksKey(disc, hdr.Kid)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig); err != nil {
		return nil, fmt.Errorf("signature invalid")
	}
	var claims oidcClaims
	plRaw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("decode claims: %w", err)
	}
	if err := json.Unmarshal(plRaw, &claims); err != nil {
		return nil, fmt.Errorf("parse claims: %w", err)
	}
	if claims.Issuer != cfg.Issuer {
		return nil, fmt.Errorf("issuer mismatch")
	}
	if !claims.audienceContains(cfg.ClientID) {
		return nil, fmt.Errorf("audience mismatch")
	}
	if claims.Expiry == 0 || now().Unix() > claims.Expiry {
		return nil, fmt.Errorf("token expired")
	}
	if claims.Nonce != wantNonce {
		return nil, fmt.Errorf("nonce mismatch")
	}
	if claims.Sub == "" {
		return nil, fmt.Errorf("missing sub")
	}
	return &claims, nil
}

// jwksKey returns the RSA public key for kid, fetching/caching (5 min) the
// JWKS document.
func (s *Service) jwksKey(disc *oidcDiscovery, kid string) (*rsa.PublicKey, error) {
	s.mu.Lock()
	if s.jwks != nil && time.Since(s.jwksAt) < 5*time.Minute {
		if k, ok := s.jwks[kid]; ok {
			s.mu.Unlock()
			return k, nil
		}
	}
	s.mu.Unlock()

	res, err := s.httpClient.Get(disc.JWKSUri)
	if err != nil {
		return nil, fmt.Errorf("fetch jwks: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch jwks: status %d", res.StatusCode)
	}
	var doc struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode jwks: %w", err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range doc.Keys {
		if k.Kty != "RSA" {
			continue
		}
		nb, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			continue
		}
		eb, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil {
			continue
		}
		e := 0
		for _, b := range eb {
			e = e<<8 | int(b)
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: e}
	}
	s.mu.Lock()
	s.jwks, s.jwksAt = keys, time.Now()
	s.mu.Unlock()
	if key, ok := keys[kid]; ok {
		return key, nil
	}
	return nil, fmt.Errorf("no JWKS key for kid %q", kid)
}
