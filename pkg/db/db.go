// Package db implements Nimbus's unified SQLite and PostgreSQL state store.
package db

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"

	_ "github.com/lib/pq"
	_ "modernc.org/sqlite"
)

// Dialect names returned by Store.Dialect.
const (
	DialectSQLite   = "sqlite"
	DialectPostgres = "postgres"
)

// DefaultSQLitePath is used when neither Config.SQLitePath nor SQLITE_PATH is set.
const DefaultSQLitePath = "./data/nimbus.db"

// Config configures the Store. Postgres is used when DatabaseURL is set,
// otherwise an embedded SQLite database at SQLitePath.
type Config struct {
	DatabaseURL     string // Postgres DSN; empty → SQLite
	AutoDatabaseURL string // optional Postgres DSN used only when reachable
	SQLitePath      string // SQLite file location (default ./data/nimbus.db)
	Ephemeral       bool   // use in-memory SQLite; incompatible with Postgres
}

// ConfigFromEnv builds a Config from DATABASE_URL and SQLITE_PATH (SPEC §3.2).
func ConfigFromEnv() Config {
	c := Config{
		DatabaseURL:     strings.TrimSpace(os.Getenv("DATABASE_URL")),
		AutoDatabaseURL: strings.TrimSpace(os.Getenv("NIMBUS_POSTGRES_AUTO_URL")),
		SQLitePath:      strings.TrimSpace(os.Getenv("SQLITE_PATH")),
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PERSIST_STATE"))) {
	case "0", "false", "no", "off":
		c.Ephemeral = true
		c.SQLitePath = ":memory:"
	}
	if c.SQLitePath == "" {
		c.SQLitePath = DefaultSQLitePath
	}
	return c
}

// Store wraps *sql.DB plus the SQL dialect. All helpers accept `?` placeholders;
// use Rebind for Postgres.
type Store struct {
	db                *sql.DB
	dialect           string
	sqlitePath        string
	backupOnce        sync.Once
	backupPath        string
	backupErr         error
	clockMu           sync.RWMutex
	clocks            map[string]func(time.Time) time.Time
	resourceMu        sync.RWMutex
	resourceAdmission ResourceAdmissionFunc
	resourceObserver  ResourceObserverFunc
}

// Open opens the store: Postgres when cfg.DatabaseURL is set, SQLite otherwise.
// For SQLite the parent directory is created when missing.
func Open(cfg Config) (*Store, error) {
	if cfg.DatabaseURL == "" && cfg.AutoDatabaseURL != "" && postgresReachable(cfg.AutoDatabaseURL) {
		cfg.DatabaseURL = cfg.AutoDatabaseURL
	}
	if cfg.Ephemeral && cfg.DatabaseURL != "" {
		return nil, fmt.Errorf("db: PERSIST_STATE=0 is incompatible with PostgreSQL")
	}
	if cfg.DatabaseURL != "" {
		d, err := sql.Open("postgres", cfg.DatabaseURL)
		if err != nil {
			return nil, fmt.Errorf("db: open postgres: %w", err)
		}
		if err := d.Ping(); err != nil {
			d.Close()
			return nil, fmt.Errorf("db: ping postgres: %w", err)
		}
		return &Store{db: d, dialect: DialectPostgres}, nil
	}

	path := cfg.SQLitePath
	if path == "" {
		path = DefaultSQLitePath
	}
	dsn := path
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if dir := filepath.Dir(path); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("db: create sqlite dir %s: %w", dir, err)
			}
		}
		dsn = "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	}
	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("db: open sqlite: %w", err)
	}
	// SQLite is a single-writer engine; one connection avoids SQLITE_BUSY churn.
	d.SetMaxOpenConns(1)
	if err := d.Ping(); err != nil {
		d.Close()
		return nil, fmt.Errorf("db: ping sqlite: %w", err)
	}
	return &Store{db: d, dialect: DialectSQLite, sqlitePath: path}, nil
}

// postgresReachable supports Docker Compose's optional postgres profile. The
// profile service is health-gated by Compose; when it is absent we fall back
// to SQLite without making the default stack depend on PostgreSQL.
func postgresReachable(dsn string) bool {
	u, err := url.Parse(dsn)
	if err != nil || u.Hostname() == "" {
		return false
	}
	port := u.Port()
	if port == "" {
		port = "5432"
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort(u.Hostname(), port), 750*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// DB exposes the underlying handle for service-specific queries.
// Always pass queries through Rebind first.
func (s *Store) DB() *sql.DB { return s.db }

// Dialect returns "sqlite" or "postgres".
func (s *Store) Dialect() string { return s.dialect }

// Close closes the underlying database handle.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// MaintenanceBackup returns the automatic pre-migration SQLite backup path.
// It is empty for in-memory SQLite, PostgreSQL, or before a maintenance
// migration has run.
func (s *Store) MaintenanceBackup() string { return s.backupPath }

// Rebind converts `?` placeholders to `$n` on Postgres; SQLite is returned as-is.
// Placeholders inside single/double quoted literals are left untouched.
func (s *Store) Rebind(query string) string {
	if s.dialect != DialectPostgres {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 0
	inSingle, inDouble := false, false
	for i := 0; i < len(query); i++ {
		c := query[i]
		switch {
		case c == '\'' && !inDouble:
			inSingle = !inSingle
			b.WriteByte(c)
		case c == '"' && !inSingle:
			inDouble = !inDouble
			b.WriteByte(c)
		case c == '?' && !inSingle && !inDouble:
			n++
			fmt.Fprintf(&b, "$%d", n)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// AutoID returns the dialect-specific auto-increment primary key clause (SPEC §2).
func (s *Store) AutoID() string {
	if s.dialect == DialectPostgres {
		return "SERIAL PRIMARY KEY"
	}
	return "INTEGER PRIMARY KEY AUTOINCREMENT"
}

// NowFunc is the legacy real-time test seam. Workspace clocks are attached to
// a Store with SetWorkspaceClock and evaluated by Store.Now; callers handling
// security, expiry, latency, migrations, and other operational concerns must
// continue to use time.Now directly.
var NowFunc = func() time.Time { return time.Now().UTC() }

// Now returns the emulated time for the request workspace. With no configured
// clock it returns the legacy NowFunc value. Clock evaluators receive a single
// captured real timestamp so scaled clocks are internally consistent.
func (s *Store) Now(ctx context.Context) time.Time {
	realNow := NowFunc().UTC()
	if s == nil {
		return realNow
	}
	workspace := workspacectx.From(ctx)
	s.clockMu.RLock()
	evaluate := s.clocks[workspace]
	s.clockMu.RUnlock()
	if evaluate == nil {
		return realNow
	}
	return evaluate(realNow).UTC()
}

// SetWorkspaceClock installs a concurrency-safe evaluator for one workspace.
// Passing nil removes that workspace's clock.
func (s *Store) SetWorkspaceClock(workspace string, evaluate func(time.Time) time.Time) {
	if s == nil {
		return
	}
	s.clockMu.Lock()
	defer s.clockMu.Unlock()
	if evaluate == nil {
		delete(s.clocks, workspace)
		return
	}
	if s.clocks == nil {
		s.clocks = map[string]func(time.Time) time.Time{}
	}
	s.clocks[workspace] = evaluate
}

func (s *Store) timestamp(ctx context.Context) string {
	return s.Now(ctx).Format(time.RFC3339Nano)
}

func wallNow() string { return time.Now().UTC().Format(time.RFC3339Nano) }
