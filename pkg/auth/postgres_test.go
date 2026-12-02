package auth

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

// TestPostgresEnterpriseIdentityMigrationAndLifecycle is an opt-in release
// gate. It prevents the additive enterprise migration and dynamic-role SQL
// from being validated only by SQLite.
func TestPostgresEnterpriseIdentityMigrationAndLifecycle(t *testing.T) {
	url := strings.TrimSpace(os.Getenv("NIMBUS_TEST_POSTGRES_AUTH_URL"))
	if url == "" {
		t.Skip("NIMBUS_TEST_POSTGRES_AUTH_URL is not set")
	}
	store, err := db.Open(db.Config{DatabaseURL: url})
	if err != nil {
		t.Fatalf("open PostgreSQL store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	migrations := append(Migrations(), workspaces.Migrations()...)
	if err := store.ApplyMigrations(migrations); err != nil {
		t.Fatalf("apply auth/workspace migrations: %v", err)
	}

	service := NewService(store, nil)
	suffix := newID()[:12]
	username := "pg-identity-" + suffix
	user, err := service.CreateUser(username, "PostgreSQL Identity", RoleViewer, "password123", "")
	if err != nil {
		t.Fatalf("create PostgreSQL user: %v", err)
	}
	t.Cleanup(func() { _ = service.DeleteUser(user.ID) })
	if !strings.HasPrefix(user.PasswordHash, "$argon2id$v=19$") || !VerifyPassword("password123", user.PasswordHash) {
		t.Fatal("PostgreSQL user did not persist a verifiable Argon2id password")
	}
	subject, group := "saml-subject-"+suffix, "saml-group-"+suffix
	if err := service.LinkExternalIdentity(user.ID, "saml", subject); err != nil {
		t.Fatalf("link external identity: %v", err)
	}
	if err := service.ReplaceExternalGroups(user.ID, "saml", []string{group}); err != nil {
		t.Fatalf("reconcile external groups: %v", err)
	}
	mapping, err := service.CreateGroupMapping(GroupMapping{
		Provider: "saml", GroupValue: group, Role: RoleDeveloper,
		Workspace: "default", WorkspaceRole: RoleAdmin,
	})
	if err != nil {
		t.Fatalf("create group mapping: %v", err)
	}
	t.Cleanup(func() { _ = service.DeleteGroupMapping(mapping.ID) })
	if role, err := service.effectiveRole(user); err != nil || role != RoleDeveloper {
		t.Fatalf("PostgreSQL effective role=%q err=%v", role, err)
	}
	if role, err := service.externalWorkspaceRole(user.ID, "default"); err != nil || role != RoleAdmin {
		t.Fatalf("PostgreSQL workspace role=%q err=%v", role, err)
	}
	_, token, err := service.CreateToken("pg-token-"+suffix, RoleDeveloper, "default", username, time.Hour)
	if err != nil {
		t.Fatalf("create owned token: %v", err)
	}
	if _, ok := service.principalFromToken(token); !ok {
		t.Fatal("PostgreSQL token rejected before deactivation")
	}
	if _, err := service.SetUserActive(user.ID, false); err != nil {
		t.Fatalf("deactivate PostgreSQL user: %v", err)
	}
	if _, ok := service.principalFromToken(token); ok {
		t.Fatal("PostgreSQL token remained valid after deactivation")
	}

	var tables int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM information_schema.tables
		WHERE table_schema='public' AND table_name IN
		('auth_external_identities','auth_groups','auth_group_members','auth_external_groups','auth_group_mappings','auth_saml_assertions')`).Scan(&tables); err != nil {
		t.Fatalf("inspect PostgreSQL identity tables: %v", err)
	}
	if tables != 6 {
		t.Fatalf("enterprise identity tables=%d, want 6", tables)
	}
	var ledger int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE name='auth/005_enterprise_identity'`).Scan(&ledger); err != nil || ledger != 1 {
		t.Fatalf("enterprise migration ledger=%d err=%v", ledger, err)
	}
}
