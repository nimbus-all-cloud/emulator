package auth

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

// Migrations returns the auth schema (SPEC-PHASE2 §1). Column types are
// TEXT-only and IDs are random hex strings, so the same DDL runs on SQLite
// and Postgres. Names carry the required "auth/" prefix.
//
// Tables:
//   - auth_users(id, username UNIQUE, display_name, role, password_hash,
//     oidc_sub, created_at, updated_at)
//   - auth_tokens(id, name, token_hash UNIQUE, role, workspace, owner,
//     expires_at, created_at, last_used_at) — `owner` is the creating user's
//     username, used for the self-or-admin rule on /api/v1/tokens.
//   - auth_meta(key PK, value) — internal secrets (session HMAC key). Kept
//     OUT of the public settings table because GET /api/v1/settings exposes
//     every settings row to any caller when auth is off and to viewers when
//     on; auth_enabled itself is non-secret and stays in settings.
func Migrations() []db.Migration {
	return []db.Migration{
		{
			Name: "auth/001_users",
			SQL: `
CREATE TABLE IF NOT EXISTS auth_users (
	id            TEXT PRIMARY KEY,
	username      TEXT NOT NULL UNIQUE,
	display_name  TEXT NOT NULL DEFAULT '',
	role          TEXT NOT NULL DEFAULT 'viewer',
	password_hash TEXT NOT NULL DEFAULT '',
	oidc_sub      TEXT NOT NULL DEFAULT '',
	created_at    TEXT NOT NULL,
	updated_at    TEXT NOT NULL
);
`,
		},
		{
			Name: "auth/002_tokens",
			SQL: `
CREATE TABLE IF NOT EXISTS auth_tokens (
	id           TEXT PRIMARY KEY,
	name         TEXT NOT NULL DEFAULT '',
	token_hash   TEXT NOT NULL UNIQUE,
	role         TEXT NOT NULL DEFAULT 'viewer',
	workspace    TEXT NOT NULL DEFAULT '',
	owner        TEXT NOT NULL DEFAULT '',
	expires_at   TEXT NOT NULL DEFAULT '',
	created_at   TEXT NOT NULL,
	last_used_at TEXT NOT NULL DEFAULT ''
);
`,
		},
		{
			Name: "auth/003_meta",
			SQL: `
CREATE TABLE IF NOT EXISTS auth_meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL DEFAULT ''
);
`,
		},
		{
			Name: "auth/004_token_scopes",
			SQL: `
ALTER TABLE auth_tokens ADD COLUMN service_scopes TEXT NOT NULL DEFAULT '[]';
UPDATE auth_tokens SET workspace = 'default' WHERE workspace = '';
`,
		},
		{
			Name:        "auth/005_enterprise_identity",
			Maintenance: true,
			SQL: `
ALTER TABLE auth_users ADD COLUMN active INTEGER NOT NULL DEFAULT 1;
CREATE TABLE IF NOT EXISTS auth_external_identities (
	provider   TEXT NOT NULL,
	subject    TEXT NOT NULL,
	user_id    TEXT NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY(provider, subject),
	UNIQUE(provider, user_id)
);
CREATE INDEX IF NOT EXISTS idx_auth_external_identities_user ON auth_external_identities(user_id);
INSERT INTO auth_external_identities(provider, subject, user_id, created_at, updated_at)
	SELECT 'oidc', oidc_sub, id, created_at, updated_at FROM auth_users WHERE oidc_sub != ''
	ON CONFLICT(provider, subject) DO NOTHING;
CREATE TABLE IF NOT EXISTS auth_groups (
	id           TEXT PRIMARY KEY,
	display_name TEXT NOT NULL,
	external_id  TEXT NOT NULL DEFAULT '',
	source       TEXT NOT NULL DEFAULT 'scim',
	created_at   TEXT NOT NULL,
	updated_at   TEXT NOT NULL,
	UNIQUE(source, display_name)
);
CREATE INDEX IF NOT EXISTS idx_auth_groups_external ON auth_groups(source, external_id);
CREATE TABLE IF NOT EXISTS auth_group_members (
	group_id   TEXT NOT NULL,
	user_id    TEXT NOT NULL,
	created_at TEXT NOT NULL,
	PRIMARY KEY(group_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_auth_group_members_user ON auth_group_members(user_id);
CREATE TABLE IF NOT EXISTS auth_external_groups (
	user_id     TEXT NOT NULL,
	provider    TEXT NOT NULL,
	group_value TEXT NOT NULL,
	updated_at  TEXT NOT NULL,
	PRIMARY KEY(user_id, provider, group_value)
);
CREATE INDEX IF NOT EXISTS idx_auth_external_groups_match ON auth_external_groups(provider, group_value);
CREATE TABLE IF NOT EXISTS auth_group_mappings (
	id             TEXT PRIMARY KEY,
	provider       TEXT NOT NULL DEFAULT '*',
	group_value    TEXT NOT NULL,
	role           TEXT NOT NULL DEFAULT '',
	workspace      TEXT NOT NULL DEFAULT '',
	workspace_role TEXT NOT NULL DEFAULT '',
	created_at     TEXT NOT NULL,
	updated_at     TEXT NOT NULL,
	UNIQUE(provider, group_value, workspace)
);
CREATE INDEX IF NOT EXISTS idx_auth_group_mappings_match ON auth_group_mappings(provider, group_value);
CREATE TABLE IF NOT EXISTS auth_saml_assertions (
	id         TEXT PRIMARY KEY,
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_auth_saml_assertions_expiry ON auth_saml_assertions(expires_at);
`,
		},
	}
}

// ts formats t in the store's timestamp format (chaos-clock aware).
func ts() string { return now().Format(time.RFC3339Nano) }

// --- settings/meta helpers ----------------------------------------------------

// settingLocked reads a value from the public settings table. Caller holds s.mu.
func (s *Service) settingLocked(key string) (string, bool) {
	var v string
	err := s.st.DB().QueryRow(s.st.Rebind(`SELECT value FROM settings WHERE key = ?`), key).Scan(&v)
	if err != nil {
		return "", false
	}
	return v, true
}

// settingMetaLocked reads an internal auth_meta value. Caller holds s.mu.
func (s *Service) settingMetaLocked(key string) (string, bool) {
	var v string
	err := s.st.DB().QueryRow(s.st.Rebind(`SELECT value FROM auth_meta WHERE key = ?`), key).Scan(&v)
	if err != nil {
		return "", false
	}
	return v, true
}

// putMetaLocked writes an internal auth_meta value. Caller holds s.mu.
func (s *Service) putMetaLocked(key, value string) error {
	_, err := s.st.DB().Exec(s.st.Rebind(
		`INSERT INTO auth_meta(key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`), key, value)
	return err
}

// --- bootstrap ----------------------------------------------------------------

// EnsureBootstrap creates the initial admin user when auth is enabled and
// auth_users is empty. The password comes from NIMBUS_ADMIN_PASSWORD or is
// random and logged exactly once (only on first creation). Idempotent.
//
// When users already exist, a configured NIMBUS_ADMIN_PASSWORD is ignored and
// a warning explains why; setting NIMBUS_ADMIN_PASSWORD_RESET=1 alongside it
// explicitly applies the configured password to the admin account instead.
func (s *Service) EnsureBootstrap() {
	if s.st == nil || !s.Enabled() {
		return
	}
	s.mu.Lock()
	if s.bootstrapped {
		s.mu.Unlock()
		return
	}
	s.bootstrapped = true
	s.mu.Unlock()

	var n int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM auth_users`).Scan(&n); err != nil {
		s.log.Warn("auth: bootstrap count users", "err", err)
		return
	}
	pw := strings.TrimSpace(os.Getenv("NIMBUS_ADMIN_PASSWORD"))
	if n > 0 {
		s.maybeResetAdminPassword(pw)
		return
	}
	generated := false
	if pw == "" {
		pw = randHex(12)
		generated = true
	}
	if _, err := s.CreateUser("admin", "Administrator", RoleAdmin, pw, ""); err != nil {
		s.log.Warn("auth: bootstrap admin user", "err", err)
		return
	}
	if generated {
		// Logged once, deliberately: there is no other recovery channel.
		s.log.Warn("nimbus auth: bootstrapped initial admin user",
			"username", "admin", "password", pw,
			"note", "change this password; or set NIMBUS_ADMIN_PASSWORD before first start")
	} else {
		s.log.Info("nimbus auth: bootstrapped initial admin user from NIMBUS_ADMIN_PASSWORD", "username", "admin")
	}
}

// maybeResetAdminPassword applies a configured NIMBUS_ADMIN_PASSWORD to the
// existing admin account only when NIMBUS_ADMIN_PASSWORD_RESET explicitly opts
// in. Without the opt-in the value is ignored (the auth database already has
// users), and the warning makes that discoverable instead of a silent no-op.
func (s *Service) maybeResetAdminPassword(pw string) {
	if pw == "" {
		return
	}
	if !envTruthy(os.Getenv("NIMBUS_ADMIN_PASSWORD_RESET")) {
		s.log.Warn("nimbus auth: NIMBUS_ADMIN_PASSWORD ignored because the auth database already has users",
			"hint", "set NIMBUS_ADMIN_PASSWORD_RESET=1 and restart to apply it to the admin account")
		return
	}
	admin, err := s.userByUsername("admin")
	if err != nil || admin == nil {
		s.log.Warn("nimbus auth: admin password reset requested but no admin user exists", "err", err)
		return
	}
	if _, err := s.UpdateUser(admin.ID, "", "", pw); err != nil {
		s.log.Warn("nimbus auth: reset admin password", "err", err)
		return
	}
	s.log.Warn("nimbus auth: reset admin password from NIMBUS_ADMIN_PASSWORD (NIMBUS_ADMIN_PASSWORD_RESET=1)",
		"username", "admin")
}

// envTruthy reports whether raw is an affirmative boolean value.
func envTruthy(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// --- users --------------------------------------------------------------------

// User is one auth_users row; PasswordHash never leaves the package.
type User struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	DisplayName  string `json:"display_name"`
	Role         string `json:"role"`
	OIDC         bool   `json:"oidc"`
	Active       bool   `json:"active"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
	PasswordHash string `json:"-"`
	OIDCSub      string `json:"-"`
}

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	var u User
	var oidcSub string
	var active int
	if err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.PasswordHash, &oidcSub, &u.CreatedAt, &u.UpdatedAt, &active); err != nil {
		return nil, err
	}
	u.OIDC = oidcSub != ""
	u.OIDCSub = oidcSub
	u.Active = active != 0
	return &u, nil
}

const userCols = `id, username, display_name, role, password_hash, oidc_sub, created_at, updated_at, active`

// CreateUser inserts a user. password may be empty for OIDC-only accounts
// (oidcSub set); role must be valid. Returns an error on duplicate username.
func (s *Service) CreateUser(username, displayName, role, password, oidcSub string) (*User, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, fmt.Errorf("username is required")
	}
	if !validRole(role) {
		return nil, fmt.Errorf("invalid role %q", role)
	}
	hash := ""
	if password != "" {
		hash = HashPassword(password)
	}
	u := &User{
		ID: newID(), Username: username, DisplayName: displayName, Role: role,
		PasswordHash: hash, OIDCSub: oidcSub, OIDC: oidcSub != "", Active: true,
		CreatedAt: ts(), UpdatedAt: ts(),
	}
	_, err := s.st.DB().Exec(s.st.Rebind(
		`INSERT INTO auth_users(`+userCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		u.ID, u.Username, u.DisplayName, u.Role, u.PasswordHash, u.OIDCSub, u.CreatedAt, u.UpdatedAt, 1)
	if err != nil {
		return nil, err
	}
	if oidcSub != "" {
		if err := s.LinkExternalIdentity(u.ID, "oidc", oidcSub); err != nil {
			_, _ = s.st.DB().Exec(s.st.Rebind(`DELETE FROM auth_users WHERE id = ?`), u.ID)
			return nil, err
		}
	}
	return u, nil
}

// ListUsers returns all users ordered by username.
func (s *Service) ListUsers() ([]*User, error) {
	rows, err := s.st.DB().Query(`SELECT ` + userCols + ` FROM auth_users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Service) userByUsername(username string) (*User, error) {
	u, err := scanUser(s.st.DB().QueryRow(s.st.Rebind(
		`SELECT `+userCols+` FROM auth_users WHERE username = ?`), username))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return u, err
}

// UserByID loads one user (nil when absent).
func (s *Service) UserByID(id string) (*User, error) {
	u, err := scanUser(s.st.DB().QueryRow(s.st.Rebind(
		`SELECT `+userCols+` FROM auth_users WHERE id = ?`), id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return u, err
}

// UserByOIDCSub loads the user mapped to an OIDC subject (nil when absent).
func (s *Service) UserByOIDCSub(sub string) (*User, error) {
	u, err := scanUser(s.st.DB().QueryRow(s.st.Rebind(
		`SELECT `+userCols+` FROM auth_users WHERE oidc_sub = ? AND oidc_sub != ''`), sub))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return u, err
}

// UpdateUser applies a partial update; empty fields are left unchanged.
func (s *Service) UpdateUser(id, displayName, role, password string) (*User, error) {
	u, err := s.UserByID(id)
	if err != nil || u == nil {
		return u, err
	}
	if displayName != "" {
		u.DisplayName = displayName
	}
	if role != "" {
		if !validRole(role) {
			return nil, fmt.Errorf("invalid role %q", role)
		}
		u.Role = role
	}
	if password != "" {
		u.PasswordHash = HashPassword(password)
	}
	u.UpdatedAt = ts()
	_, err = s.st.DB().Exec(s.st.Rebind(
		`UPDATE auth_users SET display_name = ?, role = ?, password_hash = ?, updated_at = ? WHERE id = ?`),
		u.DisplayName, u.Role, u.PasswordHash, u.UpdatedAt, id)
	return u, err
}

// upgradePasswordHash replaces a legacy or weaker password envelope only if
// no concurrent administrator update has changed it since login read it.
func (s *Service) upgradePasswordHash(id, password, previous string) error {
	_, err := s.st.DB().Exec(s.st.Rebind(
		`UPDATE auth_users SET password_hash = ?, updated_at = ? WHERE id = ? AND password_hash = ?`),
		HashPassword(password), ts(), id, previous)
	return err
}

// DeleteUser removes a user; it refuses to delete the last admin.
func (s *Service) DeleteUser(id string) error {
	u, err := s.UserByID(id)
	if err != nil {
		return err
	}
	if u == nil {
		return sql.ErrNoRows
	}
	if u.Role == RoleAdmin {
		admins, err := s.countByRole(RoleAdmin)
		if err != nil {
			return err
		}
		if admins <= 1 {
			return fmt.Errorf("cannot delete the last admin user")
		}
	}
	tx, err := s.st.DB().Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, cleanup := range []struct {
		query string
		arg   string
	}{
		{`DELETE FROM auth_tokens WHERE owner = ?`, u.Username},
		{`DELETE FROM workspace_members WHERE username = ?`, u.Username},
		{`DELETE FROM auth_group_members WHERE user_id = ?`, id},
		{`DELETE FROM auth_external_groups WHERE user_id = ?`, id},
		{`DELETE FROM auth_external_identities WHERE user_id = ?`, id},
	} {
		if _, err := tx.Exec(s.st.Rebind(cleanup.query), cleanup.arg); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(s.st.Rebind(`DELETE FROM auth_users WHERE id = ?`), id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) countByRole(role string) (int, error) {
	var n int
	err := s.st.DB().QueryRow(s.st.Rebind(
		`SELECT COUNT(*) FROM auth_users WHERE role = ? AND active = 1`), role).Scan(&n)
	return n, err
}

// --- API tokens ---------------------------------------------------------------

// Token is one auth_tokens row; the hash and plaintext never leave the package.
type Token struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Role          string `json:"role"`
	Workspace     string `json:"workspace"`
	Owner         string `json:"owner"`
	ExpiresAt     string `json:"expires_at"`
	CreatedAt     string `json:"created_at"`
	LastUsedAt    string `json:"last_used_at"`
	ServiceScopes string `json:"service_scopes"`
}

const tokenPrefix = "nim_"

// CreateToken mints a `nim_<64 hex>` token, stores only its SHA-256 hash, and
// returns the plaintext exactly once. expiresIn <= 0 means no expiry.
func (s *Service) CreateToken(name, role, workspace, owner string, expiresIn time.Duration) (*Token, string, error) {
	return s.CreateTokenWithScopes(name, role, workspace, owner, nil, expiresIn)
}

func (s *Service) CreateTokenWithScopes(name, role, workspace, owner string, scopes []string, expiresIn time.Duration) (*Token, string, error) {
	if !validRole(role) {
		return nil, "", fmt.Errorf("invalid role %q", role)
	}
	plain := tokenPrefix + randHex(32)
	sum := sha256.Sum256([]byte(plain))
	if workspace == "" {
		workspace = "default"
	}
	scopeJSON := "[]"
	if raw, err := json.Marshal(scopes); err == nil {
		scopeJSON = string(raw)
	}
	tok := &Token{
		ID: newID(), Name: name, Role: role, Workspace: workspace, Owner: owner,
		CreatedAt: ts(), ServiceScopes: scopeJSON,
	}
	if expiresIn > 0 {
		tok.ExpiresAt = now().Add(expiresIn).UTC().Format(time.RFC3339Nano)
	}
	_, err := s.st.DB().Exec(s.st.Rebind(
		`INSERT INTO auth_tokens(id, name, token_hash, role, workspace, owner, expires_at, created_at, last_used_at, service_scopes)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, '', ?)`),
		tok.ID, tok.Name, hex.EncodeToString(sum[:]), tok.Role, tok.Workspace, tok.Owner, tok.ExpiresAt, tok.CreatedAt, tok.ServiceScopes)
	if err != nil {
		return nil, "", err
	}
	return tok, plain, nil
}

// ListTokens returns all tokens, or only the caller's when owner is non-empty
// (non-admin self-scoping).
func (s *Service) ListTokens(owner string) ([]*Token, error) {
	q := `SELECT id, name, role, workspace, owner, expires_at, created_at, last_used_at, service_scopes FROM auth_tokens`
	args := []any{}
	if owner != "" {
		q += ` WHERE owner = ?`
		args = append(args, owner)
	}
	q += ` ORDER BY created_at`
	rows, err := s.st.DB().Query(s.st.Rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Token
	for rows.Next() {
		var t Token
		if err := rows.Scan(&t.ID, &t.Name, &t.Role, &t.Workspace, &t.Owner, &t.ExpiresAt, &t.CreatedAt, &t.LastUsedAt, &t.ServiceScopes); err != nil {
			return nil, err
		}
		out = append(out, &t)
	}
	return out, rows.Err()
}

// TokenByID loads one token (nil when absent).
func (s *Service) TokenByID(id string) (*Token, error) {
	var t Token
	err := s.st.DB().QueryRow(s.st.Rebind(
		`SELECT id, name, role, workspace, owner, expires_at, created_at, last_used_at, service_scopes FROM auth_tokens WHERE id = ?`), id).
		Scan(&t.ID, &t.Name, &t.Role, &t.Workspace, &t.Owner, &t.ExpiresAt, &t.CreatedAt, &t.LastUsedAt, &t.ServiceScopes)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// DeleteToken removes a token by id.
func (s *Service) DeleteToken(id string) error {
	res, err := s.st.DB().Exec(s.st.Rebind(`DELETE FROM auth_tokens WHERE id = ?`), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// principalFromToken resolves a Bearer API token to a Principal, enforcing
// expiry and stamping last_used_at.
func (s *Service) principalFromToken(plain string) (*Principal, bool) {
	sum := sha256.Sum256([]byte(plain))
	var t Token
	err := s.st.DB().QueryRow(s.st.Rebind(
		`SELECT id, name, role, workspace, owner, expires_at, created_at, last_used_at, service_scopes FROM auth_tokens WHERE token_hash = ?`),
		hex.EncodeToString(sum[:])).
		Scan(&t.ID, &t.Name, &t.Role, &t.Workspace, &t.Owner, &t.ExpiresAt, &t.CreatedAt, &t.LastUsedAt, &t.ServiceScopes)
	if err != nil {
		return nil, false
	}
	if t.ExpiresAt != "" {
		if exp, perr := time.Parse(time.RFC3339Nano, t.ExpiresAt); perr != nil || now().After(exp) {
			return nil, false
		}
	}
	if t.Owner != "" {
		owner, ownerErr := s.userByUsername(t.Owner)
		if ownerErr != nil || owner == nil || !owner.Active {
			return nil, false
		}
		effective, roleErr := s.effectiveRole(owner)
		if roleErr != nil {
			return nil, false
		}
		if roleRank(effective) < roleRank(t.Role) {
			t.Role = effective
		}
	}
	if _, err := s.st.DB().Exec(s.st.Rebind(
		`UPDATE auth_tokens SET last_used_at = ? WHERE id = ?`), ts(), t.ID); err != nil {
		s.log.Warn("auth: stamp last_used_at", "err", err)
	}
	var scopes []string
	_ = json.Unmarshal([]byte(t.ServiceScopes), &scopes)
	return &Principal{Kind: "token", Username: t.Owner, Role: t.Role, Workspace: t.Workspace, TokenID: t.ID, TokenName: t.Name, ServiceScopes: scopes}, true
}
