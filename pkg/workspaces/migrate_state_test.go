package workspaces

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

func TestProviderStateMigrationPreservesLegacyRowsAndLocalizesPrimaryKey(t *testing.T) {
	store, err := db.Open(db.Config{SQLitePath: filepath.Join(t.TempDir(), "legacy-provider.db")})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.ApplyMigrations(nil); err != nil {
		t.Fatalf("apply core migrations: %v", err)
	}
	if _, err := store.DB().Exec(`
		CREATE TABLE aws_s3_buckets (
			name TEXT PRIMARY KEY,
			region TEXT NOT NULL DEFAULT '',
			attributes TEXT NOT NULL DEFAULT '{}',
			created_at TEXT,
			updated_at TEXT
		);
		CREATE INDEX idx_legacy_s3_region ON aws_s3_buckets(region);
		INSERT INTO aws_s3_buckets(name,region,attributes,created_at,updated_at)
		VALUES ('shared','us-east-1','{}','2025-01-01T00:00:00Z','2025-01-01T00:00:00Z');
	`); err != nil {
		t.Fatalf("seed legacy provider table: %v", err)
	}

	if err := store.ApplyMigrations(Migrations()); err != nil {
		t.Fatalf("apply provider workspace migration: %v", err)
	}
	var workspace, region string
	if err := store.DB().QueryRow(`SELECT workspace,region FROM aws_s3_buckets WHERE name='shared'`).Scan(&workspace, &region); err != nil {
		t.Fatalf("read migrated provider row: %v", err)
	}
	if workspace != "default" || region != "us-east-1" {
		t.Fatalf("migrated row = workspace %q region %q", workspace, region)
	}
	if _, err := store.DB().Exec(`INSERT INTO aws_s3_buckets(workspace,name,region,attributes)
		VALUES ('team-b','shared','eu-west-1','{}')`); err != nil {
		t.Fatalf("same provider identifier in another workspace rejected: %v", err)
	}
	var count int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM aws_s3_buckets WHERE name='shared'`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("workspace-local provider rows = %d, err=%v", count, err)
	}

	primary := map[string]int{}
	rows, err := store.DB().Query(`PRAGMA table_info(aws_s3_buckets)`)
	if err != nil {
		t.Fatalf("inspect migrated provider schema: %v", err)
	}
	for rows.Next() {
		var cid, notNull, primaryOrder int
		var name, typ string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultValue, &primaryOrder); err != nil {
			rows.Close()
			t.Fatalf("scan provider schema: %v", err)
		}
		if primaryOrder > 0 {
			primary[name] = primaryOrder
		}
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("close provider schema rows: %v", err)
	}
	if primary["workspace"] != 1 || primary["name"] != 2 {
		t.Fatalf("provider primary key = %#v, want (workspace,name)", primary)
	}
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_legacy_s3_region'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("legacy secondary index not preserved: count=%d err=%v", count, err)
	}
	if err := store.ApplyMigrations(Migrations()); err != nil {
		t.Fatalf("reapply provider workspace migration: %v", err)
	}
}

func TestPostgresProviderStateMigrationPreservesLegacyRowsAndLocalizesPrimaryKey(t *testing.T) {
	url := strings.TrimSpace(os.Getenv("NIMBUS_TEST_POSTGRES_PROVIDER_MIGRATION_URL"))
	if url == "" {
		t.Skip("NIMBUS_TEST_POSTGRES_PROVIDER_MIGRATION_URL is not set")
	}
	store, err := db.Open(db.Config{DatabaseURL: url})
	if err != nil {
		t.Fatalf("open PostgreSQL store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.ApplyMigrations(nil); err != nil {
		t.Fatalf("apply PostgreSQL core migrations: %v", err)
	}
	if _, err := store.DB().Exec(`
		CREATE TABLE aws_s3_buckets (
			name TEXT PRIMARY KEY,
			region TEXT NOT NULL DEFAULT '',
			attributes TEXT NOT NULL DEFAULT '{}',
			created_at TEXT,
			updated_at TEXT
		);
		CREATE INDEX idx_legacy_s3_region ON aws_s3_buckets(region);
		INSERT INTO aws_s3_buckets(name,region,attributes,created_at,updated_at)
		VALUES ('shared','us-east-1','{}','2025-01-01T00:00:00Z','2025-01-01T00:00:00Z');
	`); err != nil {
		t.Fatalf("seed PostgreSQL legacy provider table: %v", err)
	}

	if err := store.ApplyMigrations(Migrations()); err != nil {
		t.Fatalf("apply PostgreSQL provider workspace migration: %v", err)
	}
	var workspace, region string
	if err := store.DB().QueryRow(`SELECT workspace,region FROM aws_s3_buckets WHERE name='shared'`).Scan(&workspace, &region); err != nil {
		t.Fatalf("read migrated PostgreSQL provider row: %v", err)
	}
	if workspace != "default" || region != "us-east-1" {
		t.Fatalf("migrated PostgreSQL row = workspace %q region %q", workspace, region)
	}
	if _, err := store.DB().Exec(`INSERT INTO aws_s3_buckets(workspace,name,region,attributes)
		VALUES ('team-b','shared','eu-west-1','{}')`); err != nil {
		t.Fatalf("PostgreSQL same provider identifier in another workspace rejected: %v", err)
	}
	var primaryColumns string
	if err := store.DB().QueryRow(`SELECT string_agg(kcu.column_name, ',' ORDER BY kcu.ordinal_position)
		FROM information_schema.table_constraints tc
		JOIN information_schema.key_column_usage kcu
		  ON tc.constraint_name=kcu.constraint_name AND tc.table_schema=kcu.table_schema
		WHERE tc.table_schema='public' AND tc.table_name='aws_s3_buckets' AND tc.constraint_type='PRIMARY KEY'`).Scan(&primaryColumns); err != nil {
		t.Fatalf("inspect PostgreSQL provider primary key: %v", err)
	}
	if primaryColumns != "workspace,name" {
		t.Fatalf("PostgreSQL provider primary key = %q, want workspace,name", primaryColumns)
	}
	var indexCount int
	if err := store.DB().QueryRow(`SELECT COUNT(*) FROM pg_indexes WHERE schemaname='public' AND indexname='idx_legacy_s3_region'`).Scan(&indexCount); err != nil || indexCount != 1 {
		t.Fatalf("PostgreSQL legacy secondary index missing: count=%d err=%v", indexCount, err)
	}
	if err := store.ApplyMigrations(Migrations()); err != nil {
		t.Fatalf("reapply PostgreSQL provider migrations: %v", err)
	}
}
