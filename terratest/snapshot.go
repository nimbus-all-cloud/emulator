package nimbustest

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Snapshot captures the full instance state as a self-contained SQLite
// database image (produced with VACUUM INTO, so it is consistent and free of
// WAL sidecars). Stdlib only. The instance should be quiesced (no in-flight
// provider calls) while Snapshot runs.
func (i *Instance) Snapshot(t testing.TB) []byte {
	t.Helper()
	tmp := filepath.Join(i.stateDir, fmt.Sprintf("snapshot-%d.db", time.Now().UnixNano()))
	defer os.Remove(tmp)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := i.server.DB().ExecContext(ctx, "VACUUM INTO "+sqlString(tmp)); err != nil {
		t.Fatalf("nimbustest: snapshot: %v", err)
	}
	data, err := os.ReadFile(tmp)
	if err != nil {
		t.Fatalf("nimbustest: read snapshot: %v", err)
	}
	return data
}

// Restore replaces the instance's full state with a previous Snapshot image.
// It attaches the snapshot database and copies every table's contents inside
// a single transaction: tables present in the snapshot replace their current
// contents, and tables created since the snapshot are emptied. The instance
// should be quiesced (no in-flight provider calls) while Restore runs.
func (i *Instance) Restore(t testing.TB, snap []byte) {
	t.Helper()
	if len(snap) == 0 {
		t.Fatalf("nimbustest: restore: empty snapshot")
	}
	tmp := filepath.Join(i.stateDir, fmt.Sprintf("restore-%d.db", time.Now().UnixNano()))
	defer os.Remove(tmp)
	if err := os.WriteFile(tmp, snap, 0o600); err != nil {
		t.Fatalf("nimbustest: write snapshot: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := i.server.DB()

	// ATTACH/DETACH must run outside the copy transaction (SQLite forbids
	// DETACH while a transaction is open on the attached schema).
	if _, err := db.ExecContext(ctx, "ATTACH DATABASE "+sqlString(tmp)+" AS snap"); err != nil {
		t.Fatalf("nimbustest: restore: attach: %v", err)
	}
	attached := true
	defer func() {
		if attached {
			_, _ = db.ExecContext(context.Background(), "DETACH DATABASE snap")
		}
	}()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("nimbustest: restore: begin: %v", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	mainTables, err := tableNames(ctx, tx, "main")
	if err != nil {
		t.Fatalf("nimbustest: restore: list main tables: %v", err)
	}
	snapTables, err := tableNames(ctx, tx, "snap")
	if err != nil {
		t.Fatalf("nimbustest: restore: list snapshot tables: %v", err)
	}
	inSnap := make(map[string]bool, len(snapTables))
	for _, name := range snapTables {
		inSnap[name] = true
	}

	// Empty tables that exist now but did not exist at snapshot time.
	for _, name := range mainTables {
		if name == "sqlite_sequence" || inSnap[name] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM main.`+quoteIdent(name)); err != nil {
			t.Fatalf("nimbustest: restore: clear %s: %v", name, err)
		}
	}
	// Replace snapshot-era tables with the snapshot contents.
	for _, name := range snapTables {
		if name == "sqlite_sequence" {
			continue // handled below, only when main also has it
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM main.`+quoteIdent(name)); err != nil {
			t.Fatalf("nimbustest: restore: clear %s: %v", name, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO main.`+quoteIdent(name)+` SELECT * FROM snap.`+quoteIdent(name)); err != nil {
			t.Fatalf("nimbustest: restore: copy %s: %v", name, err)
		}
	}
	// Keep AUTOINCREMENT counters consistent when both sides track them.
	if inSnap["sqlite_sequence"] && contains(mainTables, "sqlite_sequence") {
		if _, err := tx.ExecContext(ctx, `DELETE FROM main.sqlite_sequence`); err != nil {
			t.Fatalf("nimbustest: restore: clear sqlite_sequence: %v", err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO main.sqlite_sequence SELECT * FROM snap.sqlite_sequence`); err != nil {
			t.Fatalf("nimbustest: restore: copy sqlite_sequence: %v", err)
		}
	}

	if err := tx.Commit(); err != nil {
		t.Fatalf("nimbustest: restore: commit: %v", err)
	}
	committed = true
	if _, err := db.ExecContext(context.Background(), "DETACH DATABASE snap"); err != nil {
		t.Fatalf("nimbustest: restore: detach: %v", err)
	}
	attached = false
}

// tableNames lists user tables in the given attached schema.
func tableNames(ctx context.Context, tx *sql.Tx, schema string) ([]string, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT name FROM `+quoteIdent(schema)+`.sqlite_master WHERE type='table'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func contains(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

// sqlString quotes s as a SQLite string literal.
func sqlString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// quoteIdent quotes s as a SQLite identifier.
func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}
