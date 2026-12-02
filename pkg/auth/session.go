package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

// Sessions are stateless HMAC-SHA256-signed tokens carried in the `nim_sess`
// cookie (or as a Bearer value): base64url(payload) + "." + hex(hmac).
// The signing key is a random 256-bit secret generated on first use and
// stored in the internal auth_meta table (never exposed via /api/v1/settings).
// Sessions expire after sessionTTL (12h); the role is re-read from auth_users
// on every verification so role changes and deletions take effect immediately.

const (
	// SessionCookie is the cookie name for browser sessions.
	SessionCookie = "nim_sess"
	sessionTTL    = 12 * time.Hour
)

type sessionPayload struct {
	Username string `json:"u"`
	Expiry   int64  `json:"e"`
}

// sessionSecret returns the HMAC key, generating and persisting it on first
// use. It lives in auth_meta (not the public settings table).
func (s *Service) sessionSecret() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessSecret != "" {
		return s.sessSecret
	}
	if v, ok := s.settingMetaLocked("session_secret"); ok && v != "" {
		s.sessSecret = v
		return v
	}
	secret := randHex(32)
	if err := s.putMetaLocked("session_secret", secret); err != nil {
		s.log.Warn("auth: persist session secret", "err", err)
	}
	s.sessSecret = secret
	return secret
}

// mintSession issues a signed session token for username (12h expiry).
func (s *Service) mintSession(username string) string {
	p := sessionPayload{Username: username, Expiry: now().Add(sessionTTL).Unix()}
	raw, _ := json.Marshal(p)
	body := base64.RawURLEncoding.EncodeToString(raw)
	return body + "." + s.sign(body)
}

func (s *Service) sign(body string) string {
	mac := hmac.New(sha256.New, []byte(s.sessionSecret()))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

// verifySession validates a session token and resolves it to a Principal,
// re-reading the user's role from auth_users. ok=false on any failure.
func (s *Service) verifySession(tok string) (*Principal, bool) {
	parts := strings.Split(tok, ".")
	if len(parts) != 2 {
		return nil, false
	}
	mac := hmac.New(sha256.New, []byte(s.sessionSecret()))
	mac.Write([]byte(parts[0]))
	if !hmac.Equal([]byte(parts[1]), []byte(hex.EncodeToString(mac.Sum(nil)))) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, false
	}
	var p sessionPayload
	if err := json.Unmarshal(raw, &p); err != nil || p.Username == "" {
		return nil, false
	}
	if now().Unix() > p.Expiry {
		return nil, false
	}
	u, err := s.userByUsername(p.Username)
	if err != nil || u == nil || !u.Active {
		return nil, false
	}
	role, err := s.effectiveRole(u)
	if err != nil {
		s.log.Warn("auth: resolve external role", "username", u.Username, "err", err)
		return nil, false
	}
	return &Principal{Kind: "user", Username: u.Username, Role: role}, true
}
