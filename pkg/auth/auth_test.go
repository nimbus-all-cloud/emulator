package auth

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

func testStore(t *testing.T) *db.Store {
	t.Helper()
	st, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	migrations := append(Migrations(), workspaces.Migrations()...)
	if err := st.ApplyMigrations(migrations); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func testService(t *testing.T) *Service {
	t.Helper()
	return NewService(testStore(t), nil)
}

func TestAuthenticationEnvironmentOverride(t *testing.T) {
	st := testStore(t)
	if _, err := st.DB().Exec(st.Rebind(
		`INSERT INTO settings(key, value) VALUES (?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value`), "auth_enabled", "true"); err != nil {
		t.Fatalf("persist auth setting: %v", err)
	}

	for _, value := range []string{"0", "false", "no", "off"} {
		t.Run("force-off-"+value, func(t *testing.T) {
			t.Setenv("NIMBUS_AUTH", value)
			if NewService(st, nil).Enabled() {
				t.Fatalf("NIMBUS_AUTH=%q did not override persisted auth_enabled=true", value)
			}
		})
	}

	t.Run("empty-defers-to-setting", func(t *testing.T) {
		t.Setenv("NIMBUS_AUTH", "")
		if !NewService(st, nil).Enabled() {
			t.Fatal("empty NIMBUS_AUTH did not defer to persisted auth_enabled=true")
		}
	})

	for _, value := range []string{"1", "true", "yes", "on"} {
		t.Run("force-on-"+value, func(t *testing.T) {
			t.Setenv("NIMBUS_AUTH", value)
			if !NewService(nil, nil).Enabled() {
				t.Fatalf("NIMBUS_AUTH=%q did not enable auth", value)
			}
		})
	}
}

func TestS3AuthenticationErrorUsesRESTXML(t *testing.T) {
	recorder := httptest.NewRecorder()
	writeProviderAuthError(recorder, "aws", "s3", http.StatusUnauthorized,
		"authentication required", "use the bundled nimbus proxy endpoint (default http://localhost:1705) or send X-Nimbus-Token")

	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/xml" {
		t.Fatalf("Content-Type = %q, want application/xml", got)
	}
	body := recorder.Body.String()
	for _, want := range []string{"<Code>Unauthorized</Code>", "authentication required", "X-Nimbus-Token", "nimbus proxy", "http://localhost:1705"} {
		if !strings.Contains(body, want) {
			t.Fatalf("S3 auth error missing %q: %s", want, body)
		}
	}
}

func TestProviderDenialLogsActionableSafeContext(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", "provider-log-test-password")
	var output bytes.Buffer
	service := NewService(testStore(t), slog.New(slog.NewTextHandler(&output, nil)))
	nextCalled := false
	handler := service.ProviderInterceptor()("aws", "s3", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		nextCalled = true
	}))
	request := httptest.NewRequest(http.MethodPut, "/aws/private?credential=do-not-log", nil)
	request.Header.Set("X-Nimbus-Request-ID", "req_dashboard_denied")
	request.Header.Set("X-Nimbus-Workspace", "default")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if nextCalled || response.Code != http.StatusUnauthorized {
		t.Fatalf("denied provider call: next=%t status=%d", nextCalled, response.Code)
	}
	logs := output.String()
	for _, want := range []string{
		"level=WARN",
		`msg="auth: provider request denied"`,
		"method=PUT",
		"path=/aws/private",
		"provider=aws",
		"service=s3",
		"status=401",
		`reason="authentication required"`,
		"credential_source=none",
		"workspace=default",
		"request_id=req_dashboard_denied",
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("denial log missing %q: %s", want, logs)
		}
	}
	if strings.Contains(logs, "do-not-log") {
		t.Fatalf("denial log disclosed query data: %s", logs)
	}
}

func TestBootstrapIgnoresConfiguredPasswordWithExistingUsers(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", "first-password")
	store := testStore(t)
	NewService(store, nil).EnsureBootstrap()

	// A restart with a different configured password must not silently change
	// the admin password: existing databases ignore it without the explicit
	// reset opt-in.
	t.Setenv("NIMBUS_ADMIN_PASSWORD", "second-password")
	var output bytes.Buffer
	restarted := NewService(store, slog.New(slog.NewTextHandler(&output, nil)))
	restarted.EnsureBootstrap()

	admin, err := restarted.userByUsername("admin")
	if err != nil || admin == nil {
		t.Fatalf("load admin: %v", err)
	}
	if !VerifyPassword("first-password", admin.PasswordHash) {
		t.Fatal("original admin password no longer verifies")
	}
	if VerifyPassword("second-password", admin.PasswordHash) {
		t.Fatal("configured password was applied without NIMBUS_ADMIN_PASSWORD_RESET")
	}
	if logs := output.String(); !strings.Contains(logs, "NIMBUS_ADMIN_PASSWORD ignored") ||
		!strings.Contains(logs, "NIMBUS_ADMIN_PASSWORD_RESET") {
		t.Fatalf("ignored-password warning missing or unactionable: %s", logs)
	}
	if strings.Contains(output.String(), "second-password") {
		t.Fatal("warning disclosed the configured password")
	}
}

func TestBootstrapResetAppliesConfiguredPassword(t *testing.T) {
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", "first-password")
	store := testStore(t)
	NewService(store, nil).EnsureBootstrap()

	t.Setenv("NIMBUS_ADMIN_PASSWORD", "second-password")
	t.Setenv("NIMBUS_ADMIN_PASSWORD_RESET", "1")
	restarted := NewService(store, nil)
	restarted.EnsureBootstrap()

	admin, err := restarted.userByUsername("admin")
	if err != nil || admin == nil {
		t.Fatalf("load admin: %v", err)
	}
	if !VerifyPassword("second-password", admin.PasswordHash) {
		t.Fatal("reset did not apply the configured admin password")
	}
	if VerifyPassword("first-password", admin.PasswordHash) {
		t.Fatal("previous admin password still verifies after reset")
	}

	// The reset opt-in without a configured password must not clear it.
	t.Setenv("NIMBUS_ADMIN_PASSWORD", "")
	third := NewService(store, nil)
	third.EnsureBootstrap()
	admin, err = third.userByUsername("admin")
	if err != nil || admin == nil {
		t.Fatalf("reload admin: %v", err)
	}
	if !VerifyPassword("second-password", admin.PasswordHash) {
		t.Fatal("reset opt-in without a password changed the admin password")
	}
}

func TestEmbeddedProxyCredentialIsProviderOnly(t *testing.T) {
	const internalToken = "not-a-secret-test-token"
	t.Setenv(internalProxyTokenEnv, internalToken)
	t.Setenv("NIMBUS_PROXY_WORKSPACE", "default")

	svc := testService(t)
	p, ok := svc.principalFromProviderCredential(internalToken)
	if !ok {
		t.Fatal("embedded proxy credential was not accepted for provider traffic")
	}
	if p.Username != "docker-sdk-proxy" || p.Role != RoleDeveloper || p.Workspace != "default" {
		t.Fatalf("embedded proxy principal = %+v", p)
	}
	if got := svc.identify(httptest.NewRequest(http.MethodGet, "/api/v1/resources", nil)); got != nil {
		t.Fatalf("anonymous admin request unexpectedly identified as %+v", got)
	}
	adminReq := httptest.NewRequest(http.MethodGet, "/api/v1/resources", nil)
	adminReq.Header.Set("Authorization", "Bearer "+internalToken)
	if got := svc.identify(adminReq); got != nil {
		t.Fatalf("embedded proxy credential authenticated an admin request: %+v", got)
	}
	if _, ok := svc.principalFromProviderCredential(internalToken + "x"); ok {
		t.Fatal("incorrect embedded proxy credential was accepted")
	}
}

func TestPasswordHashVerify(t *testing.T) {
	h := HashPassword("correct horse battery staple")
	if !strings.HasPrefix(h, "$argon2id$v=19$") {
		t.Fatalf("password hash does not use the versioned Argon2id envelope: %q", h)
	}
	if !VerifyPassword("correct horse battery staple", h) {
		t.Fatal("valid password rejected")
	}
	if VerifyPassword("wrong", h) {
		t.Fatal("invalid password accepted")
	}
	if h2 := HashPassword("correct horse battery staple"); h2 == h {
		t.Fatal("salts not randomized: identical hashes")
	}
	if VerifyPassword("x", "garbage") || VerifyPassword("x", "nocolon") {
		t.Fatal("malformed stored hash accepted")
	}
}

func TestLegacyPasswordVerificationRequestsUpgrade(t *testing.T) {
	salt := "0123456789abcdef0123456789abcdef"
	legacy := salt + ":" + hex.EncodeToString(deriveLegacyPassword("legacy-password", salt))
	valid, upgrade := verifyPassword("legacy-password", legacy)
	if !valid || !upgrade {
		t.Fatalf("legacy password valid=%v upgrade=%v, want true/true", valid, upgrade)
	}
	if valid, _ := verifyPassword("wrong", legacy); valid {
		t.Fatal("legacy hash accepted the wrong password")
	}
	valid, upgrade = verifyPassword("legacy-password", HashPassword("legacy-password"))
	if !valid || upgrade {
		t.Fatalf("current password valid=%v upgrade=%v, want true/false", valid, upgrade)
	}
}

func TestEnterpriseIdentitySQLiteUpgradeBacksUpAndBackfills(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-nimbus.db")
	legacyStore, err := db.Open(db.Config{SQLitePath: path})
	if err != nil {
		t.Fatal(err)
	}
	if err := legacyStore.ApplyMigrations(Migrations()[:4]); err != nil {
		legacyStore.Close()
		t.Fatalf("apply pre-identity migrations: %v", err)
	}
	salt := "0123456789abcdef0123456789abcdef"
	legacyHash := salt + ":" + hex.EncodeToString(deriveLegacyPassword("legacy-password", salt))
	if _, err := legacyStore.DB().Exec(legacyStore.Rebind(`INSERT INTO auth_users
		(id,username,display_name,role,password_hash,oidc_sub,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?)`), "legacy-user-id", "legacy-user", "Legacy User", RoleDeveloper,
		legacyHash, "legacy-oidc-subject", "2026-01-01T00:00:00Z", "2026-01-01T00:00:00Z"); err != nil {
		legacyStore.Close()
		t.Fatal(err)
	}
	if err := legacyStore.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := db.Open(db.Config{SQLitePath: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = upgraded.Close() })
	if err := upgraded.ApplyMigrations(Migrations()); err != nil {
		t.Fatalf("apply enterprise identity migration: %v", err)
	}
	backup := upgraded.MaintenanceBackup()
	if backup == "" {
		t.Fatal("enterprise maintenance migration did not create an SQLite backup")
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("stat enterprise migration backup: %v", err)
	}

	backupStore, err := db.Open(db.Config{SQLitePath: backup})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = backupStore.Close() })
	var activeColumns int
	if err := backupStore.DB().QueryRow(`SELECT COUNT(*) FROM pragma_table_info('auth_users') WHERE name='active'`).Scan(&activeColumns); err != nil {
		t.Fatalf("inspect backup auth schema: %v", err)
	}
	if activeColumns != 0 {
		t.Fatal("pre-enterprise backup unexpectedly contains the active column")
	}
	var backedUpHash string
	if err := backupStore.DB().QueryRow(`SELECT password_hash FROM auth_users WHERE id='legacy-user-id'`).Scan(&backedUpHash); err != nil || backedUpHash != legacyHash {
		t.Fatalf("backup did not preserve legacy credential: hash=%q err=%v", backedUpHash, err)
	}

	service := NewService(upgraded, nil)
	user, err := service.UserByID("legacy-user-id")
	if err != nil || user == nil || !user.Active {
		t.Fatalf("migrated user=%+v err=%v", user, err)
	}
	linked, err := service.UserByExternalIdentity("oidc", "legacy-oidc-subject")
	if err != nil || linked == nil || linked.ID != user.ID {
		t.Fatalf("OIDC identity backfill=%+v err=%v", linked, err)
	}
	if err := service.upgradePasswordHash(user.ID, "legacy-password", legacyHash); err != nil {
		t.Fatalf("soft-upgrade legacy password: %v", err)
	}
	var currentHash string
	if err := upgraded.DB().QueryRow(`SELECT password_hash FROM auth_users WHERE id='legacy-user-id'`).Scan(&currentHash); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(currentHash, "$argon2id$v=19$") || !VerifyPassword("legacy-password", currentHash) {
		t.Fatal("legacy credential was not upgraded to Argon2id")
	}
	if err := upgraded.ApplyMigrations(Migrations()); err != nil {
		t.Fatalf("reapply enterprise identity migration: %v", err)
	}
}

func TestSessionRoundTrip(t *testing.T) {
	svc := testService(t)
	if _, err := svc.CreateUser("carol", "", RoleDeveloper, "password123", ""); err != nil {
		t.Fatalf("create user: %v", err)
	}
	tok := svc.mintSession("carol")
	p, ok := svc.verifySession(tok)
	if !ok {
		t.Fatal("valid session rejected")
	}
	if p.Username != "carol" || p.Role != RoleDeveloper || p.Kind != "user" {
		t.Fatalf("unexpected principal: %+v", p)
	}
	// Tampered payload/signature rejected.
	if _, ok := svc.verifySession(tok[:len(tok)-2] + "zz"); ok {
		t.Fatal("tampered session accepted")
	}
	// Role changes take effect immediately (role re-read from DB).
	if _, err := svc.UpdateUser(pID(t, svc, "carol"), "", RoleViewer, ""); err != nil {
		t.Fatalf("update user: %v", err)
	}
	p, ok = svc.verifySession(tok)
	if !ok || p.Role != RoleViewer {
		t.Fatalf("role change not reflected: %+v ok=%v", p, ok)
	}
	// Deleted user invalidates the session.
	u, _ := svc.userByUsername("carol")
	if err := svc.DeleteUser(u.ID); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	if _, ok := svc.verifySession(tok); ok {
		t.Fatal("session for deleted user accepted")
	}
}

func TestSessionExpired(t *testing.T) {
	svc := testService(t)
	if _, err := svc.CreateUser("dave", "", RoleViewer, "password123", ""); err != nil {
		t.Fatalf("create user: %v", err)
	}
	raw, _ := json.Marshal(sessionPayload{Username: "dave", Expiry: now().Add(-time.Hour).Unix()})
	body := base64.RawURLEncoding.EncodeToString(raw)
	if _, ok := svc.verifySession(body + "." + svc.sign(body)); ok {
		t.Fatal("expired session accepted")
	}
}

func pID(t *testing.T, svc *Service, username string) string {
	t.Helper()
	u, err := svc.userByUsername(username)
	if err != nil || u == nil {
		t.Fatalf("user %q: %v", username, err)
	}
	return u.ID
}

func TestTokenLifecycle(t *testing.T) {
	svc := testService(t)
	if _, err := svc.CreateUser("admin", "Admin", RoleAdmin, "password123", ""); err != nil {
		t.Fatalf("create token owner: %v", err)
	}
	tok, plain, err := svc.CreateToken("ci", RoleDeveloper, "ws-dev", "admin", time.Hour)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	if !strings.HasPrefix(plain, "nim_") || len(plain) != 4+64 {
		t.Fatalf("token format: %q", plain)
	}
	p, ok := svc.principalFromToken(plain)
	if !ok {
		t.Fatal("valid token rejected")
	}
	if p.Role != RoleDeveloper || p.Workspace != "ws-dev" || p.Username != "admin" || p.Kind != "token" {
		t.Fatalf("unexpected principal: %+v", p)
	}
	// Plaintext is never stored: only the hash is.
	re, err := svc.TokenByID(tok.ID)
	if err != nil || re == nil {
		t.Fatalf("reload token: %v", err)
	}
	if re.LastUsedAt == "" {
		t.Fatal("last_used_at not stamped")
	}
	if _, ok := svc.principalFromToken("nim_" + strings.Repeat("0", 64)); ok {
		t.Fatal("unknown token accepted")
	}
	if err := svc.DeleteToken(tok.ID); err != nil {
		t.Fatalf("delete token: %v", err)
	}
	if _, ok := svc.principalFromToken(plain); ok {
		t.Fatal("deleted token accepted")
	}
	if err := svc.DeleteToken(tok.ID); err == nil {
		t.Fatal("double delete should fail")
	}
}

func TestTokenExpiry(t *testing.T) {
	svc := testService(t)
	if _, err := svc.CreateUser("admin", "Admin", RoleAdmin, "password123", ""); err != nil {
		t.Fatalf("create token owner: %v", err)
	}
	_, plain, err := svc.CreateToken("short", RoleViewer, "", "admin", time.Millisecond)
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, ok := svc.principalFromToken(plain); ok {
		t.Fatal("expired token accepted")
	}
}

func TestUserStore(t *testing.T) {
	svc := testService(t)
	if _, err := svc.CreateUser("eve", "Eve", RoleAdmin, "password123", ""); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.CreateUser("eve", "", RoleViewer, "password123", ""); err == nil {
		t.Fatal("duplicate username allowed")
	}
	if _, err := svc.CreateUser("bad", "", "superuser", "password123", ""); err == nil {
		t.Fatal("invalid role allowed")
	}
	users, err := svc.ListUsers()
	if err != nil || len(users) != 1 {
		t.Fatalf("list: %v n=%d", err, len(users))
	}
	// Last-admin protection.
	if err := svc.DeleteUser(users[0].ID); err == nil {
		t.Fatal("deleted last admin")
	}
	if _, err := svc.CreateUser("root", "", RoleAdmin, "password123", ""); err != nil {
		t.Fatalf("create second admin: %v", err)
	}
	if err := svc.DeleteUser(users[0].ID); err != nil {
		t.Fatalf("delete with remaining admin: %v", err)
	}
}

func TestExternalGroupMappingsAreDynamic(t *testing.T) {
	svc := testService(t)
	user, err := svc.CreateUser("directory-user", "Directory User", RoleViewer, "", "")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if _, err := svc.CreateGroupMapping(GroupMapping{
		Provider: "oidc", GroupValue: "platform-admins", Role: RoleDeveloper,
	}); err != nil {
		t.Fatalf("create deployment mapping: %v", err)
	}
	if _, err := svc.CreateGroupMapping(GroupMapping{
		Provider: "oidc", GroupValue: "platform-admins", Workspace: "default", WorkspaceRole: RoleAdmin,
	}); err != nil {
		t.Fatalf("create workspace mapping: %v", err)
	}
	if err := svc.ReplaceExternalGroups(user.ID, "oidc", []string{"platform-admins"}); err != nil {
		t.Fatalf("replace groups: %v", err)
	}
	if role, err := svc.effectiveRole(user); err != nil || role != RoleDeveloper {
		t.Fatalf("effective role = %q err=%v, want developer", role, err)
	}
	if role, err := svc.externalWorkspaceRole(user.ID, "default"); err != nil || role != RoleAdmin {
		t.Fatalf("workspace role = %q err=%v, want admin", role, err)
	}
	if err := svc.ReplaceExternalGroups(user.ID, "oidc", nil); err != nil {
		t.Fatalf("remove groups: %v", err)
	}
	if role, err := svc.effectiveRole(user); err != nil || role != RoleViewer {
		t.Fatalf("role after removal = %q err=%v, want viewer", role, err)
	}
	if role, err := svc.externalWorkspaceRole(user.ID, "default"); err != nil || role != "" {
		t.Fatalf("workspace role after removal = %q err=%v, want none", role, err)
	}
}

func TestOneGroupMappingCanGrantDeploymentAndWorkspaceRoles(t *testing.T) {
	svc := testService(t)
	user, err := svc.CreateUser("combined-mapping", "Combined Mapping", RoleViewer, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateGroupMapping(GroupMapping{
		Provider: "saml", GroupValue: "combined-access", Role: RoleDeveloper,
		Workspace: "default", WorkspaceRole: RoleAdmin,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ReplaceExternalGroups(user.ID, "saml", []string{"combined-access"}); err != nil {
		t.Fatal(err)
	}
	if role, err := svc.effectiveRole(user); err != nil || role != RoleDeveloper {
		t.Fatalf("deployment role=%q err=%v, want developer", role, err)
	}
	if role, err := svc.externalWorkspaceRole(user.ID, "default"); err != nil || role != RoleAdmin {
		t.Fatalf("workspace role=%q err=%v, want admin", role, err)
	}
}

func TestDeactivationRevokesSessionAndOwnedToken(t *testing.T) {
	svc := testService(t)
	user, err := svc.CreateUser("leaver", "Leaver", RoleDeveloper, "password123", "")
	if err != nil {
		t.Fatal(err)
	}
	session := svc.mintSession(user.Username)
	_, token, err := svc.CreateToken("leaver-ci", RoleDeveloper, "default", user.Username, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.verifySession(session); !ok {
		t.Fatal("session was invalid before deactivation")
	}
	if _, ok := svc.principalFromToken(token); !ok {
		t.Fatal("token was invalid before deactivation")
	}
	if _, err := svc.SetUserActive(user.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.verifySession(session); ok {
		t.Fatal("deactivated user's session remained valid")
	}
	if _, ok := svc.principalFromToken(token); ok {
		t.Fatal("deactivated user's token remained valid")
	}
}

func TestDeleteUserCleansIdentityStateAndOwnedTokens(t *testing.T) {
	svc := testService(t)
	user, err := svc.CreateUser("departed", "Departed User", RoleViewer, "password123", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.LinkExternalIdentity(user.ID, "scim", "directory-subject-42"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateDirectoryGroup("departed-group", "group-42", "scim", []string{user.ID}); err != nil {
		t.Fatal(err)
	}
	_, token, err := svc.CreateToken("departed-token", RoleViewer, "default", user.Username, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteUser(user.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.principalFromToken(token); ok {
		t.Fatal("deleted user's token remained valid")
	}
	if linked, err := svc.UserByExternalIdentity("scim", "directory-subject-42"); err != nil || linked != nil {
		t.Fatalf("external identity survived deletion: user=%+v err=%v", linked, err)
	}
	for table, column := range map[string]string{
		"auth_tokens":              "owner",
		"auth_group_members":       "user_id",
		"auth_external_groups":     "user_id",
		"auth_external_identities": "user_id",
	} {
		argument := user.ID
		if column == "owner" {
			argument = user.Username
		}
		var count int
		query := fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s=?", table, column)
		if err := svc.st.DB().QueryRow(svc.st.Rebind(query), argument).Scan(&count); err != nil || count != 0 {
			t.Fatalf("%s cleanup count=%d err=%v", table, count, err)
		}
	}
	replacement, err := svc.CreateUser("replacement", "Replacement", RoleViewer, "password123", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.LinkExternalIdentity(replacement.ID, "scim", "directory-subject-42"); err != nil {
		t.Fatalf("reusing deleted external identity: %v", err)
	}
}

func TestRoleMatrix(t *testing.T) {
	cases := []struct {
		role, method, path string
		want               bool
	}{
		{RoleAdmin, "GET", "/users", true},
		{RoleAdmin, "DELETE", "/users/x", true},
		{RoleAdmin, "POST", "/services/aws/s3/toggle", true},
		{RoleDeveloper, "GET", "/resources", true},
		{RoleDeveloper, "POST", "/services/aws/s3/toggle", true},
		{RoleDeveloper, "POST", "/tokens", true},
		{RoleDeveloper, "GET", "/users", false},
		{RoleDeveloper, "DELETE", "/users/x", false},
		{RoleViewer, "GET", "/resources", true},
		{RoleViewer, "GET", "/tokens", true},
		{RoleViewer, "POST", "/tokens", false},
		{RoleViewer, "POST", "/services/aws/s3/toggle", false},
		{RoleViewer, "DELETE", "/requests", false},
		{RoleViewer, "GET", "/users", false},
	}
	for _, c := range cases {
		if got := roleAllows(c.role, c.method, c.path); got != c.want {
			t.Errorf("roleAllows(%s, %s, %s) = %v, want %v", c.role, c.method, c.path, got, c.want)
		}
	}
}
