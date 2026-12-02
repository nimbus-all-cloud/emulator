package db

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

func openPostgresFromEnv(t *testing.T, key string) *Store {
	t.Helper()
	url := strings.TrimSpace(os.Getenv(key))
	if url == "" {
		t.Skip(key + " is not set")
	}
	store, err := Open(Config{DatabaseURL: url})
	if err != nil {
		t.Fatalf("open PostgreSQL store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(Config{SQLitePath: filepath.Join(t.TempDir(), "nimbus-test.db")})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestOpenCreatesParentDir(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "nested", "deep", "nimbus.db")
	s, err := Open(Config{SQLitePath: p})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()
	if s.Dialect() != DialectSQLite {
		t.Fatalf("dialect = %q, want sqlite", s.Dialect())
	}
}

func TestApplyMigrationsIdempotent(t *testing.T) {
	s := openTemp(t)
	custom := []Migration{
		{Name: "test/001_thing", SQL: `CREATE TABLE IF NOT EXISTS thing (id TEXT PRIMARY KEY, note TEXT DEFAULT 'a;b'); INSERT INTO thing(id, note) VALUES ('x', 'semi;colon');`},
		{Name: "test/002_more", SQL: `ALTER TABLE thing ADD COLUMN extra TEXT DEFAULT '';`},
	}
	for i := 0; i < 3; i++ {
		if err := s.ApplyMigrations(custom); err != nil {
			t.Fatalf("apply round %d: %v", i, err)
		}
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	// Every core migration plus two custom migrations.
	if want := len(coreMigrationNames) + 2; n != want {
		t.Fatalf("applied migrations = %d, want %d", n, want)
	}
	// statement splitting kept the semicolon inside the literal intact
	var note string
	if err := s.DB().QueryRow(`SELECT note FROM thing WHERE id='x'`).Scan(&note); err != nil {
		t.Fatalf("select: %v", err)
	}
	if note != "semi;colon" {
		t.Fatalf("note = %q", note)
	}
	// core tables exist
	for _, tbl := range []string{"resources", "audit_logs", "api_requests", "service_config", "settings", "resource_links"} {
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM ` + tbl).Scan(&n); err != nil {
			t.Fatalf("core table %s missing: %v", tbl, err)
		}
	}
}

func TestWorkspaceMaintenanceMigrationBacksUpAndPreservesLegacyState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	s, err := Open(Config{SQLitePath: path})
	if err != nil {
		t.Fatalf("open legacy store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.ensureMigrationTable(); err != nil {
		t.Fatalf("create migration table: %v", err)
	}
	for _, migration := range coreMigrations(DialectSQLite) {
		if migration.Name == migWorkspaceScope {
			continue
		}
		if err := s.applyOne(migration); err != nil {
			t.Fatalf("apply legacy migration %s: %v", migration.Name, err)
		}
	}
	const legacyID = "aws/s3/bucket/legacy"
	if _, err := s.DB().Exec(`INSERT INTO resources
		(id,provider,service,type,name,region,attributes,cost_monthly,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)`, legacyID, "aws", "s3", "bucket", "legacy", "us-east-1", `{}`, 0,
		"2025-01-01T00:00:00Z", "2025-01-01T00:00:00Z"); err != nil {
		t.Fatalf("seed legacy resource: %v", err)
	}

	if err := s.ApplyMigrations(nil); err != nil {
		t.Fatalf("apply workspace migration: %v", err)
	}
	backup := s.MaintenanceBackup()
	if backup == "" {
		t.Fatal("maintenance migration did not report a backup path")
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("maintenance backup missing: %v", err)
	}
	var workspace string
	if err := s.DB().QueryRow(`SELECT workspace FROM resources WHERE id=?`, legacyID).Scan(&workspace); err != nil {
		t.Fatalf("read migrated legacy resource: %v", err)
	}
	if workspace != workspacectx.DefaultName {
		t.Fatalf("legacy resource workspace = %q, want default", workspace)
	}
	if _, err := s.DB().Exec(`INSERT INTO resources
		(workspace,id,provider,service,type,name,region,attributes,cost_monthly,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`, "team-b", legacyID, "aws", "s3", "bucket", "legacy", "us-east-1", `{}`, 0,
		"2025-01-01T00:00:00Z", "2025-01-01T00:00:00Z"); err != nil {
		t.Fatalf("workspace-local duplicate identifier rejected: %v", err)
	}

	backupStore, err := Open(Config{SQLitePath: backup})
	if err != nil {
		t.Fatalf("open maintenance backup: %v", err)
	}
	t.Cleanup(func() { _ = backupStore.Close() })
	var backedUpName string
	if err := backupStore.DB().QueryRow(`SELECT name FROM resources WHERE id=?`, legacyID).Scan(&backedUpName); err != nil {
		t.Fatalf("legacy resource absent from backup: %v", err)
	}
	var workspaceColumns int
	rows, err := backupStore.DB().Query(`PRAGMA table_info(resources)`)
	if err != nil {
		t.Fatalf("inspect backup schema: %v", err)
	}
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, typ string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			t.Fatalf("scan backup schema: %v", err)
		}
		if name == "workspace" {
			workspaceColumns++
		}
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("close backup schema rows: %v", err)
	}
	if workspaceColumns != 0 {
		t.Fatal("pre-migration backup unexpectedly contains workspace schema")
	}

	if err := s.ApplyMigrations(nil); err != nil {
		t.Fatalf("reapply migrations: %v", err)
	}
	if s.MaintenanceBackup() != backup {
		t.Fatalf("idempotent migration replaced backup: %q -> %q", backup, s.MaintenanceBackup())
	}
}

func TestPostgresWorkspaceMaintenanceMigrationPreservesLegacyState(t *testing.T) {
	s := openPostgresFromEnv(t, "NIMBUS_TEST_POSTGRES_MIGRATION_URL")
	if err := s.ensureMigrationTable(); err != nil {
		t.Fatalf("create migration table: %v", err)
	}
	for _, migration := range coreMigrations(DialectPostgres) {
		if migration.Name == migWorkspaceScope {
			continue
		}
		if err := s.applyOne(migration); err != nil {
			t.Fatalf("apply legacy migration %s: %v", migration.Name, err)
		}
	}
	const legacyID = "aws/s3/bucket/legacy-postgres"
	if _, err := s.DB().Exec(s.Rebind(`INSERT INTO resources
		(id,provider,service,type,name,region,attributes,cost_monthly,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)`), legacyID, "aws", "s3", "bucket", "legacy-postgres", "us-east-1", `{}`, 0,
		"2025-01-01T00:00:00Z", "2025-01-01T00:00:00Z"); err != nil {
		t.Fatalf("seed PostgreSQL legacy resource: %v", err)
	}

	if err := s.ApplyMigrations(nil); err != nil {
		t.Fatalf("apply PostgreSQL workspace migration: %v", err)
	}
	if backup := s.MaintenanceBackup(); backup != "" {
		t.Fatalf("PostgreSQL unexpectedly reported local backup %q", backup)
	}
	var workspace string
	if err := s.DB().QueryRow(s.Rebind(`SELECT workspace FROM resources WHERE id=?`), legacyID).Scan(&workspace); err != nil {
		t.Fatalf("read migrated PostgreSQL resource: %v", err)
	}
	if workspace != workspacectx.DefaultName {
		t.Fatalf("legacy PostgreSQL resource workspace = %q, want default", workspace)
	}
	if _, err := s.DB().Exec(s.Rebind(`INSERT INTO resources
		(workspace,id,provider,service,type,name,region,attributes,cost_monthly,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`), "team-b", legacyID, "aws", "s3", "bucket", "legacy-postgres", "eu-west-1", `{}`, 0,
		"2025-01-01T00:00:00Z", "2025-01-01T00:00:00Z"); err != nil {
		t.Fatalf("PostgreSQL workspace-local duplicate identifier rejected: %v", err)
	}
	var primaryColumns string
	if err := s.DB().QueryRow(`SELECT string_agg(kcu.column_name, ',' ORDER BY kcu.ordinal_position)
		FROM information_schema.table_constraints tc
		JOIN information_schema.key_column_usage kcu
		  ON tc.constraint_name=kcu.constraint_name AND tc.table_schema=kcu.table_schema
		WHERE tc.table_schema='public' AND tc.table_name='resources' AND tc.constraint_type='PRIMARY KEY'`).Scan(&primaryColumns); err != nil {
		t.Fatalf("inspect PostgreSQL resources primary key: %v", err)
	}
	if primaryColumns != "workspace,id" {
		t.Fatalf("PostgreSQL resources primary key = %q, want workspace,id", primaryColumns)
	}
	if err := s.ApplyMigrations(nil); err != nil {
		t.Fatalf("reapply PostgreSQL migrations: %v", err)
	}
}

func TestPostgresConcurrentMigrationsConverge(t *testing.T) {
	first := openPostgresFromEnv(t, "NIMBUS_TEST_POSTGRES_CONCURRENT_URL")
	url := strings.TrimSpace(os.Getenv("NIMBUS_TEST_POSTGRES_CONCURRENT_URL"))
	second, err := Open(Config{DatabaseURL: url})
	if err != nil {
		t.Fatalf("open second PostgreSQL store: %v", err)
	}
	t.Cleanup(func() { _ = second.Close() })
	if err := first.ApplyMigrations(nil); err != nil {
		t.Fatalf("prepare core migrations: %v", err)
	}
	migrations := []Migration{{
		Name: "test/pg_concurrent_001",
		SQL:  `SELECT pg_sleep(0.25); CREATE TABLE concurrent_migration_probe (id TEXT PRIMARY KEY);`,
	}}
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, store := range []*Store{first, second} {
		wg.Add(1)
		go func(store *Store) {
			defer wg.Done()
			<-start
			errs <- store.ApplyMigrations(migrations)
		}(store)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent PostgreSQL migration: %v", err)
		}
	}
	var count int
	if err := first.DB().QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE name='test/pg_concurrent_001'`).Scan(&count); err != nil {
		t.Fatalf("count concurrent migration ledger row: %v", err)
	}
	if count != 1 {
		t.Fatalf("concurrent migration ledger rows = %d, want 1", count)
	}
}

func TestRebind(t *testing.T) {
	pg := &Store{dialect: DialectPostgres}
	got := pg.Rebind(`SELECT * FROM t WHERE a=? AND b='?' AND c=?`)
	want := `SELECT * FROM t WHERE a=$1 AND b='?' AND c=$2`
	if got != want {
		t.Fatalf("rebind = %q, want %q", got, want)
	}
	sl := &Store{dialect: DialectSQLite}
	if got := sl.Rebind(`a=?`); got != `a=?` {
		t.Fatalf("sqlite rebind changed query: %q", got)
	}
	if pg.AutoID() != "SERIAL PRIMARY KEY" {
		t.Fatalf("pg AutoID = %q", pg.AutoID())
	}
	if sl.AutoID() != "INTEGER PRIMARY KEY AUTOINCREMENT" {
		t.Fatalf("sqlite AutoID = %q", sl.AutoID())
	}
}

func TestSplitStatements(t *testing.T) {
	script := `
-- a comment; with semicolon
CREATE TABLE a (x TEXT DEFAULT ';');
/* block; comment */
INSERT INTO a VALUES ('it''s;fine');
`
	stmts := SplitStatements(script)
	if len(stmts) != 2 {
		t.Fatalf("got %d statements: %#v", len(stmts), stmts)
	}
}

func TestResourceRoundTrip(t *testing.T) {
	s := openTemp(t)
	if err := s.ApplyMigrations(nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	r := Resource{Provider: "aws", Service: "s3", Type: "bucket", Name: "demo", Region: "us-east-1", Attributes: `{"versioning":false}`}
	if err := s.RegisterResource(r); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := s.RegisterResource(Resource{Provider: "aws", Service: "sqs", Type: "queue", Name: "q1"}); err != nil {
		t.Fatalf("register q1: %v", err)
	}

	got, err := s.GetResource("aws/s3/bucket/demo")
	if err != nil || got == nil {
		t.Fatalf("get: %v %v", got, err)
	}
	if got.Region != "us-east-1" || got.CreatedAt == "" {
		t.Fatalf("unexpected resource: %+v", got)
	}

	// upsert updates attributes but keeps created_at
	r.Attributes = `{"versioning":true}`
	if err := s.RegisterResource(r); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	all, err := s.ListResources("", "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("list len = %d, want 2 (upsert must not duplicate)", len(all))
	}
	got, _ = s.GetResource("aws/s3/bucket/demo")
	if got.Attributes != `{"versioning":true}` {
		t.Fatalf("upsert did not update attributes: %s", got.Attributes)
	}

	awsOnly, _ := s.ListResources("aws", "")
	if len(awsOnly) != 2 {
		t.Fatalf("provider filter len = %d, want 2", len(awsOnly))
	}
	sqsOnly, _ := s.ListResources("aws", "sqs")
	if len(sqsOnly) != 1 || sqsOnly[0].Name != "q1" {
		t.Fatalf("service filter: %+v", sqsOnly)
	}

	if err := s.DeregisterResource("aws", "s3", "bucket", "demo"); err != nil {
		t.Fatalf("deregister: %v", err)
	}
	gone, err := s.GetResource("aws/s3/bucket/demo")
	if err != nil || gone != nil {
		t.Fatalf("expected gone, got %+v err=%v", gone, err)
	}

	// links
	if err := s.AddLink("aws/sns/topic/t", "aws/sqs/queue/q1", "subscribes"); err != nil {
		t.Fatalf("add link: %v", err)
	}
	links, err := s.ListLinks()
	if err != nil || len(links) != 1 {
		t.Fatalf("links: %+v %v", links, err)
	}
	if err := s.RemoveLinksFor("aws/sqs/queue/q1"); err != nil {
		t.Fatalf("remove links: %v", err)
	}
	links, _ = s.ListLinks()
	if len(links) != 0 {
		t.Fatalf("links not removed: %+v", links)
	}
}

func TestAuditAndRequests(t *testing.T) {
	s := openTemp(t)
	if err := s.ApplyMigrations(nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := s.WriteAudit(AuditEntry{Provider: "aws", Service: "s3", Action: "PUT /demo", Principal: "AKID", Status: 200}); err != nil {
		t.Fatalf("write audit: %v", err)
	}
	if err := s.WriteRequest(RequestEntry{Provider: "aws", Service: "s3", Method: "PUT", Path: "/demo", Status: 200, LatencyMs: 3}); err != nil {
		t.Fatalf("write request: %v", err)
	}
	if err := s.WriteRequest(RequestEntry{Provider: "gcp", Service: "gcs", Method: "GET", Path: "/b", Status: 404}); err != nil {
		t.Fatalf("write request 2: %v", err)
	}
	aud, err := s.ListAudit(10, 0)
	if err != nil || len(aud) != 1 {
		t.Fatalf("audit: %+v %v", aud, err)
	}
	reqs, err := s.ListRequests(10, 0, "aws")
	if err != nil || len(reqs) != 1 || reqs[0].Path != "/demo" {
		t.Fatalf("requests: %+v %v", reqs, err)
	}
	all, _ := s.ListRequests(10, 0, "")
	if len(all) != 2 {
		t.Fatalf("all requests len = %d, want 2", len(all))
	}
	if err := s.ClearRequests(); err != nil {
		t.Fatalf("clear: %v", err)
	}
	all, _ = s.ListRequests(10, 0, "")
	if len(all) != 0 {
		t.Fatalf("after clear len = %d", len(all))
	}
}
