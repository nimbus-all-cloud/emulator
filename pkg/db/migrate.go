package db

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Migration is a named bundle of DDL owned by one service (SPEC §4.2).
// Name must be unique, e.g. "aws/s3/001_init". Never edit an applied
// migration; add a new one with a higher sequence.
type Migration struct {
	Name        string
	SQL         string
	Maintenance bool
	Apply       func(*Store, *sql.Tx) error
}

// ApplyMigrations applies the core migrations followed by ms, each at most
// once, tracked in schema_migrations(name PK, applied_at). It is idempotent
// and safe to call on every startup. Migrations are applied in name-sorted
// order; each runs in its own transaction. SQL may contain multiple
// statements separated by `;`.
func (s *Store) ApplyMigrations(ms []Migration) error {
	if err := s.ensureMigrationTable(); err != nil {
		return err
	}
	applied, err := s.appliedMigrations()
	if err != nil {
		return err
	}

	all := make([]Migration, 0, len(coreMigrationNames)+len(ms))
	for _, m := range coreMigrations(s.dialect) {
		all = append(all, m)
	}
	all = append(all, ms...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].Name < all[j].Name })

	for _, m := range all {
		if m.Name == "" {
			return fmt.Errorf("db: migration with empty name")
		}
		if applied[m.Name] {
			continue
		}
		if err := s.applyOne(m); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureMigrationTable() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		name TEXT PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`)
	if err != nil {
		return fmt.Errorf("db: create schema_migrations: %w", err)
	}
	return nil
}

func (s *Store) appliedMigrations() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT name FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("db: list schema_migrations: %w", err)
	}
	defer rows.Close()
	applied := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("db: scan schema_migrations: %w", err)
		}
		applied[name] = true
	}
	return applied, rows.Err()
}

func (s *Store) applyOne(m Migration) error {
	if m.Maintenance {
		s.backupOnce.Do(func() { s.backupPath, s.backupErr = s.backupSQLite() })
		if s.backupErr != nil {
			return fmt.Errorf("db: backup before migration %s: %w", m.Name, s.backupErr)
		}
	}
	stmts := SplitStatements(m.SQL)
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("db: begin migration %s: %w", m.Name, err)
	}
	// PostgreSQL replicas may start simultaneously against one empty/shared
	// database. Serialize each migration transaction, then re-check the ledger
	// under that lock: the applied map loaded by ApplyMigrations can be stale by
	// the time this transaction begins. The same re-check also makes direct
	// applyOne calls safely idempotent on SQLite.
	if s.dialect == DialectPostgres {
		if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(564922039)`); err != nil {
			tx.Rollback()
			return fmt.Errorf("db: lock migration %s: %w", m.Name, err)
		}
	}
	var alreadyApplied int
	if err := tx.QueryRow(s.Rebind(`SELECT COUNT(*) FROM schema_migrations WHERE name = ?`), m.Name).Scan(&alreadyApplied); err != nil {
		tx.Rollback()
		return fmt.Errorf("db: recheck migration %s: %w", m.Name, err)
	}
	if alreadyApplied > 0 {
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("db: finish skipped migration %s: %w", m.Name, err)
		}
		return nil
	}
	for _, st := range stmts {
		if _, err := tx.Exec(st); err != nil {
			tx.Rollback()
			return fmt.Errorf("db: migration %s: %w\nstatement: %s", m.Name, err, st)
		}
	}
	if m.Apply != nil {
		if err := m.Apply(s, tx); err != nil {
			tx.Rollback()
			return fmt.Errorf("db: migration %s: %w", m.Name, err)
		}
	}
	if _, err := tx.Exec(s.Rebind(`INSERT INTO schema_migrations(name, applied_at) VALUES (?, ?)`), m.Name, wallNow()); err != nil {
		tx.Rollback()
		return fmt.Errorf("db: record migration %s: %w", m.Name, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db: commit migration %s: %w", m.Name, err)
	}
	return nil
}

// backupSQLite creates a consistent, timestamped database copy before a
// maintenance migration. VACUUM INTO includes committed WAL pages and leaves
// the source untouched. PostgreSQL uses transactional DDL/advisory locking
// and therefore has no local backup path.
func (s *Store) backupSQLite() (string, error) {
	if s.dialect != DialectSQLite || s.sqlitePath == "" || s.sqlitePath == ":memory:" || strings.HasPrefix(s.sqlitePath, "file:") {
		return "", nil
	}
	stamp := time.Now().UTC().Format("20060102T150405.000000000Z")
	backup := s.sqlitePath + ".pre-workspaces-" + stamp + ".bak"
	abs, err := filepath.Abs(backup)
	if err != nil {
		return "", err
	}
	quoted := strings.ReplaceAll(abs, "'", "''")
	if _, err := s.db.Exec("VACUUM INTO '" + quoted + "'"); err != nil {
		return "", err
	}
	return abs, nil
}

// SplitStatements splits a multi-statement SQL script on `;` boundaries that
// are outside string literals and comments. Empty and comment-only fragments
// are dropped.
func SplitStatements(script string) []string {
	var stmts []string
	var cur strings.Builder
	inSingle, inDouble, inLineComment, inBlockComment := false, false, false, false
	flush := func() {
		s := strings.TrimSpace(cur.String())
		cur.Reset()
		if s != "" {
			stmts = append(stmts, s)
		}
	}
	for i := 0; i < len(script); i++ {
		c := script[i]
		var next byte
		if i+1 < len(script) {
			next = script[i+1]
		}
		switch {
		case inLineComment:
			if c == '\n' {
				inLineComment = false
			}
		case inBlockComment:
			if c == '*' && next == '/' {
				inBlockComment = false
				i++
			}
		case inSingle:
			cur.WriteByte(c)
			if c == '\'' {
				if next == '\'' { // escaped quote ''
					cur.WriteByte(next)
					i++
				} else {
					inSingle = false
				}
			}
		case inDouble:
			cur.WriteByte(c)
			if c == '"' {
				inDouble = false
			}
		case c == '-' && next == '-':
			inLineComment = true
			i++
		case c == '/' && next == '*':
			inBlockComment = true
			i++
		case c == '\'':
			inSingle = true
			cur.WriteByte(c)
		case c == '"':
			inDouble = true
			cur.WriteByte(c)
		case c == ';':
			flush()
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	return stmts
}
