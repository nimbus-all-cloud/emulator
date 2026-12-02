package pods

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// sqliteMagic is the header of every SQLite database file.
const sqliteMagic = "SQLite format 3\x00"

// restoreExcluded tables are management-plane state that a load must NOT
// touch: the pod registry itself (otherwise a load would erase pods saved
// after the snapshot, including the pod being loaded), workspace locks (a
// load must not release the caller-held lock guarding it), and the migration
// ledger (the live schema version wins).
var restoreExcluded = map[string]bool{
	"pods":                          true,
	"pod_versions":                  true,
	"pod_locks":                     true,
	"schema_migrations":             true,
	"settings":                      true,
	"auth_users":                    true,
	"auth_tokens":                   true,
	"auth_meta":                     true,
	"workspaces":                    true,
	"workspace_members":             true,
	"workspace_service_permissions": true,
	"test_sessions":                 true,
}

// Snapshot capture/restore matrix (SPEC-PHASE2 §2 "Load safety"):
//
//	save on SQLite     → VACUUM INTO a temp file (consistent, no WAL sidecars)
//	save on Postgres   → per-table row copy OUT into a temp SQLite file, so
//	                     pods remain portable/downloadable on shared Postgres
//	load on SQLite     → gunzip + ATTACH + per-table replace in one tx
//	load on Postgres   → gunzip + per-table delete/insert in one tx, values
//	                     coerced to the target column's information_schema type
//
// The snapshot bytes are always a gzipped SQLite database image, regardless
// of the live store dialect.

// capture produces the gzipped snapshot image of the current store state.
// Callers should quiesce in-flight provider calls; restores are
// single-flighted by the caller (Server.loadMu).
func (s *Server) capture(ctx context.Context) ([]byte, error) {
	return captureSnapshot(ctx, s.store)
}

func captureSnapshot(ctx context.Context, st *db.Store) ([]byte, error) {
	tmp, err := os.CreateTemp("", "nimbus-pod-snap-*.db")
	if err != nil {
		return nil, err
	}
	path := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(path)
	// SQLite creates the target itself (VACUUM INTO refuses existing files on
	// some builds); the Postgres exporter opens the path as a database.
	_ = os.Remove(path)

	switch st.Dialect() {
	case db.DialectPostgres:
		if err := exportPostgresToSQLite(ctx, st, path); err != nil {
			return nil, err
		}
	default:
		if _, err := st.DB().ExecContext(ctx, "VACUUM INTO "+sqlString(path)); err != nil {
			return nil, fmt.Errorf("vacuum into: %w", err)
		}
	}
	if err := filterSnapshotWorkspace(ctx, path, workspacectx.From(ctx)); err != nil {
		return nil, err
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return gzipBytes(raw)
}

// restore replaces the live store contents with the gzipped snapshot image.
// Callers MUST hold Server.loadMu (single-flight).
func (s *Server) restore(ctx context.Context, blob []byte) error {
	return restoreSnapshot(ctx, s.store, blob)
}

func restoreSnapshot(ctx context.Context, st *db.Store, blob []byte) error {
	raw, err := gunzipBytes(blob)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "nimbus-pod-restore-*.db")
	if err != nil {
		return err
	}
	path := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(path)
		return err
	}
	_ = tmp.Close()
	defer os.Remove(path)

	if st.Dialect() == db.DialectPostgres {
		return restorePostgresFromSQLite(ctx, st, path, workspacectx.From(ctx))
	}
	return restoreSQLiteFromFile(ctx, st, path, workspacectx.From(ctx))
}

// filterSnapshotWorkspace removes every other workspace from the portable
// artifact. Management-plane tables are retained only as empty/schema data
// and are excluded during restore. A non-default pod refuses to capture any
// populated legacy table that has not yet adopted the workspace column.
func filterSnapshotWorkspace(ctx context.Context, path, workspace string) error {
	sdb, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		return err
	}
	defer sdb.Close()
	rows, err := sdb.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name != 'sqlite_sequence'`)
	if err != nil {
		return err
	}
	var tables []string
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			rows.Close()
			return err
		}
		tables = append(tables, table)
	}
	rows.Close()
	for _, table := range tables {
		if restoreExcluded[table] {
			if _, err := sdb.ExecContext(ctx, `DELETE FROM `+quoteIdent(table)); err != nil {
				return err
			}
			continue
		}
		cols, err := sqliteColumns(ctx, sdb, table)
		if err != nil {
			return err
		}
		if containsStr(cols, "workspace") {
			if _, err := sdb.ExecContext(ctx, `DELETE FROM `+quoteIdent(table)+` WHERE workspace != ?`, workspace); err != nil {
				return err
			}
			continue
		}
		if workspace != workspacectx.DefaultName {
			var count int
			if err := sdb.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+quoteIdent(table)).Scan(&count); err != nil {
				return err
			}
			if count > 0 {
				return fmt.Errorf("pod capture refused: table %s is not workspace-scoped", table)
			}
		}
	}
	return nil
}

// validateSnapshot checks that an uploaded blob is a gzipped SQLite image.
func validateSnapshot(blob []byte) error {
	raw, err := gunzipBytes(blob)
	if err != nil {
		return err
	}
	if len(raw) < len(sqliteMagic) || !strings.HasPrefix(string(raw), sqliteMagic) {
		return fmt.Errorf("invalid pod blob: not a gzipped SQLite snapshot")
	}
	return nil
}

// readLimited reads the request body up to limit bytes.
func readLimited(r *http.Request, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("pod blob too large (limit %d bytes)", limit)
	}
	return body, nil
}

func gzipBytes(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if _, err := zw.Write(raw); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func gunzipBytes(blob []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		return nil, fmt.Errorf("invalid pod blob: not gzip: %w", err)
	}
	defer zr.Close()
	raw, err := io.ReadAll(zr)
	if err != nil {
		return nil, fmt.Errorf("invalid pod blob: gunzip: %w", err)
	}
	return raw, nil
}

// ---------------------------------------------------------------------------
// SQLite restore: ATTACH the snapshot and copy tables inside one tx.
// Adapted from terratest/snapshot.go (same technique, errors instead of
// t.Fatalf; terratest is a test helper and must not be imported here).
// ---------------------------------------------------------------------------

func restoreSQLiteFromFile(ctx context.Context, st *db.Store, path, workspace string) error {
	dbh := st.DB()
	// ATTACH/DETACH must run outside the copy transaction (SQLite forbids
	// DETACH while a transaction is open on the attached schema).
	if _, err := dbh.ExecContext(ctx, "ATTACH DATABASE "+sqlString(path)+" AS snap"); err != nil {
		return fmt.Errorf("attach snapshot: %w", err)
	}
	attached := true
	defer func() {
		if attached {
			_, _ = dbh.ExecContext(context.Background(), "DETACH DATABASE snap")
		}
	}()

	tx, err := dbh.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("restore: begin: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	mainTables, err := sqliteTableNames(ctx, tx, "main")
	if err != nil {
		return fmt.Errorf("restore: list main tables: %w", err)
	}
	snapTables, err := sqliteTableNames(ctx, tx, "snap")
	if err != nil {
		return fmt.Errorf("restore: list snapshot tables: %w", err)
	}
	inSnap := make(map[string]bool, len(snapTables))
	for _, name := range snapTables {
		inSnap[name] = true
	}

	// Empty tables that exist now but did not exist at snapshot time.
	for _, name := range mainTables {
		if name == "sqlite_sequence" || inSnap[name] || restoreExcluded[name] {
			continue
		}
		workspaceColumn, err := sqliteTxHasColumn(ctx, tx, "main", name, "workspace")
		if err != nil {
			return err
		}
		query := `DELETE FROM main.` + quoteIdent(name)
		var args []any
		if workspaceColumn {
			query += ` WHERE workspace = ?`
			args = append(args, workspace)
		} else if workspace != workspacectx.DefaultName {
			continue
		}
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("restore: clear %s: %w", name, err)
		}
	}
	// Replace snapshot-era tables with the snapshot contents.
	for _, name := range snapTables {
		if name == "sqlite_sequence" || restoreExcluded[name] {
			continue // sqlite_sequence handled below; management tables untouched
		}
		if !containsStr(mainTables, name) {
			continue // snapshot table not in current schema: nothing to restore into
		}
		workspaceColumn, err := sqliteTxHasColumn(ctx, tx, "main", name, "workspace")
		if err != nil {
			return err
		}
		deleteQuery := `DELETE FROM main.` + quoteIdent(name)
		insertQuery := `INSERT INTO main.` + quoteIdent(name) + ` SELECT * FROM snap.` + quoteIdent(name)
		var args []any
		if workspaceColumn {
			deleteQuery += ` WHERE workspace = ?`
			insertQuery += ` WHERE workspace = ?`
			args = append(args, workspace)
		} else if workspace != workspacectx.DefaultName {
			continue
		}
		if _, err := tx.ExecContext(ctx, deleteQuery, args...); err != nil {
			return fmt.Errorf("restore: clear %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, insertQuery, args...); err != nil {
			return fmt.Errorf("restore: copy %s: %w", name, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("restore: commit: %w", err)
	}
	committed = true
	if _, err := dbh.ExecContext(context.Background(), "DETACH DATABASE snap"); err != nil {
		return fmt.Errorf("restore: detach: %w", err)
	}
	attached = false
	return nil
}

func sqliteTxHasColumn(ctx context.Context, tx *sql.Tx, schema, table, column string) (bool, error) {
	rows, err := tx.QueryContext(ctx, `PRAGMA `+quoteIdent(schema)+`.table_info(`+quoteIdent(table)+`)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func sqliteTableNames(ctx context.Context, tx *sql.Tx, schema string) ([]string, error) {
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

// ---------------------------------------------------------------------------
// Postgres export: copy every public table's rows OUT into a SQLite file, so
// pods are downloadable/portable even when the live store is shared Postgres.
// ---------------------------------------------------------------------------

type pgColumn struct {
	Name     string
	DataType string // information_schema data_type, e.g. "text", "integer", "bytea"
}

func exportPostgresToSQLite(ctx context.Context, st *db.Store, path string) error {
	sdb, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		return fmt.Errorf("open snapshot sqlite: %w", err)
	}
	defer sdb.Close()
	sdb.SetMaxOpenConns(1)

	tables, err := postgresTables(ctx, st)
	if err != nil {
		return err
	}
	for _, table := range tables {
		cols, err := postgresColumns(ctx, st, table)
		if err != nil {
			return err
		}
		if len(cols) == 0 {
			continue
		}
		if err := createSQLiteMirror(ctx, sdb, table, cols); err != nil {
			return err
		}
		if err := copyTableToSQLite(ctx, st, sdb, table, cols); err != nil {
			return err
		}
	}
	return nil
}

func postgresTables(ctx context.Context, st *db.Store) ([]string, error) {
	rows, err := st.DB().QueryContext(ctx,
		`SELECT table_name FROM information_schema.tables
		 WHERE table_schema = 'public' AND table_type = 'BASE TABLE' ORDER BY table_name`)
	if err != nil {
		return nil, fmt.Errorf("list postgres tables: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func postgresColumns(ctx context.Context, st *db.Store, table string) ([]pgColumn, error) {
	rows, err := st.DB().QueryContext(ctx, st.Rebind(
		`SELECT column_name, data_type FROM information_schema.columns
		 WHERE table_schema = 'public' AND table_name = ? ORDER BY ordinal_position`), table)
	if err != nil {
		return nil, fmt.Errorf("list postgres columns for %s: %w", table, err)
	}
	defer rows.Close()
	var out []pgColumn
	for rows.Next() {
		var c pgColumn
		if err := rows.Scan(&c.Name, &c.DataType); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// sqliteTypeFor maps a Postgres data_type onto a SQLite affinity for the
// portable snapshot file.
func sqliteTypeFor(pgType string) string {
	switch pgType {
	case "integer", "bigint", "smallint", "serial", "bigserial":
		return "INTEGER"
	case "real", "double precision", "numeric":
		return "REAL"
	case "bytea":
		return "BLOB"
	case "boolean":
		return "INTEGER"
	default:
		return "TEXT"
	}
}

func createSQLiteMirror(ctx context.Context, sdb *sql.DB, table string, cols []pgColumn) error {
	var defs []string
	for _, c := range cols {
		defs = append(defs, quoteIdent(c.Name)+" "+sqliteTypeFor(c.DataType))
	}
	// Data container only — intentionally no constraints/indexes.
	q := `CREATE TABLE IF NOT EXISTS ` + quoteIdent(table) + ` (` + strings.Join(defs, ", ") + `)`
	if _, err := sdb.ExecContext(ctx, q); err != nil {
		return fmt.Errorf("create snapshot table %s: %w", table, err)
	}
	return nil
}

func copyTableToSQLite(ctx context.Context, st *db.Store, sdb *sql.DB, table string, cols []pgColumn) error {
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = quoteIdent(c.Name)
	}
	sel := `SELECT ` + strings.Join(names, ", ") + ` FROM ` + quoteIdent(table)
	rows, err := st.DB().QueryContext(ctx, sel)
	if err != nil {
		return fmt.Errorf("export %s: %w", table, err)
	}
	defer rows.Close()

	tx, err := sdb.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ph := strings.TrimSuffix(strings.Repeat("?,", len(cols)), ",")
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO `+quoteIdent(table)+` (`+strings.Join(names, ", ")+`) VALUES (`+ph+`)`)
	if err != nil {
		return fmt.Errorf("export %s: prepare: %w", table, err)
	}
	defer stmt.Close()

	for rows.Next() {
		vals := make([]any, len(cols))
		dest := make([]any, len(cols))
		for i := range vals {
			dest[i] = &vals[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return fmt.Errorf("export %s: scan: %w", table, err)
		}
		for i, c := range cols {
			vals[i] = normalizeValue(vals[i], c.DataType)
		}
		if _, err := stmt.ExecContext(ctx, vals...); err != nil {
			return fmt.Errorf("export %s: insert: %w", table, err)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return tx.Commit()
}

// normalizeValue converts driver-returned values into portable forms for the
// SQLite snapshot file (TEXT/INTEGER/REAL/BLOB only).
func normalizeValue(v any, pgType string) any {
	switch t := v.(type) {
	case nil:
		return nil
	case []byte:
		if pgType == "bytea" {
			return t
		}
		return string(t)
	case string:
		return t
	case bool:
		if t {
			return int64(1)
		}
		return int64(0)
	case time.Time:
		return t.UTC().Format(time.RFC3339Nano)
	default:
		return v // int64 / float64 pass through
	}
}

// ---------------------------------------------------------------------------
// Postgres restore: per-table delete + insert in one transaction, copying
// rows from the snapshot SQLite file with values coerced to each target
// column's information_schema type.
// ---------------------------------------------------------------------------

func restorePostgresFromSQLite(ctx context.Context, st *db.Store, path, workspace string) error {
	sdb, err := sql.Open("sqlite", "file:"+path+"&mode=ro")
	if err != nil {
		return fmt.Errorf("open snapshot sqlite: %w", err)
	}
	defer sdb.Close()

	var snapTables []string
	rows, err := sdb.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table'`)
	if err != nil {
		return fmt.Errorf("list snapshot tables: %w", err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		if name != "sqlite_sequence" {
			snapTables = append(snapTables, name)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	inSnap := make(map[string]bool, len(snapTables))
	for _, t := range snapTables {
		inSnap[t] = true
	}

	pgTables, err := postgresTables(ctx, st)
	if err != nil {
		return err
	}

	tx, err := st.DB().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("restore: begin: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	// Empty live tables that did not exist at snapshot time.
	for _, table := range pgTables {
		if inSnap[table] || restoreExcluded[table] {
			continue
		}
		cols, err := postgresColumns(ctx, st, table)
		if err != nil {
			return err
		}
		query := `DELETE FROM ` + quoteIdent(table)
		var args []any
		if pgHasColumn(cols, "workspace") {
			query += ` WHERE workspace = ?`
			args = append(args, workspace)
		} else if workspace != workspacectx.DefaultName {
			continue
		}
		if _, err := tx.ExecContext(ctx, st.Rebind(query), args...); err != nil {
			return fmt.Errorf("restore: clear %s: %w", table, err)
		}
	}
	// Replace snapshot-era tables with the snapshot contents.
	for _, table := range snapTables {
		if !containsStr(pgTables, table) || restoreExcluded[table] {
			continue
		}
		cols, err := postgresColumns(ctx, st, table)
		if err != nil {
			return err
		}
		if err := copyTableToPostgres(ctx, tx, st, sdb, table, cols, workspace); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("restore: commit: %w", err)
	}
	committed = true
	return nil
}

func copyTableToPostgres(ctx context.Context, tx *sql.Tx, st *db.Store, sdb *sql.DB, table string, cols []pgColumn, workspace string) error {
	// Intersect target columns with what the snapshot actually carries.
	snapCols, err := sqliteColumns(ctx, sdb, table)
	if err != nil {
		return err
	}
	var use []pgColumn
	for _, c := range cols {
		if containsStr(snapCols, c.Name) {
			use = append(use, c)
		}
	}
	if len(use) == 0 {
		return nil
	}
	names := make([]string, len(use))
	for i, c := range use {
		names[i] = quoteIdent(c.Name)
	}

	sourceQuery := `SELECT ` + strings.Join(names, ", ") + ` FROM ` + quoteIdent(table)
	var sourceArgs []any
	if pgHasColumn(use, "workspace") {
		sourceQuery += ` WHERE workspace = ?`
		sourceArgs = append(sourceArgs, workspace)
	} else if workspace != workspacectx.DefaultName {
		return nil
	}
	src, err := sdb.QueryContext(ctx, sourceQuery, sourceArgs...)
	if err != nil {
		return fmt.Errorf("restore: read snapshot %s: %w", table, err)
	}
	defer src.Close()

	deleteQuery := `DELETE FROM ` + quoteIdent(table)
	var deleteArgs []any
	if pgHasColumn(cols, "workspace") {
		deleteQuery += ` WHERE workspace = ?`
		deleteArgs = append(deleteArgs, workspace)
	}
	if _, err := tx.ExecContext(ctx, st.Rebind(deleteQuery), deleteArgs...); err != nil {
		return fmt.Errorf("restore: clear %s: %w", table, err)
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(use)), ",")
	stmt, err := tx.PrepareContext(ctx, st.Rebind(
		`INSERT INTO `+quoteIdent(table)+` (`+strings.Join(names, ", ")+`) VALUES (`+ph+`)`))
	if err != nil {
		return fmt.Errorf("restore: prepare %s: %w", table, err)
	}
	defer stmt.Close()

	for src.Next() {
		vals := make([]any, len(use))
		dest := make([]any, len(use))
		for i := range vals {
			dest[i] = &vals[i]
		}
		if err := src.Scan(dest...); err != nil {
			return fmt.Errorf("restore: scan snapshot %s: %w", table, err)
		}
		for i, c := range use {
			coerced, err := coerceForPostgres(vals[i], c.DataType)
			if err != nil {
				return fmt.Errorf("restore: %s.%s: %w", table, c.Name, err)
			}
			vals[i] = coerced
		}
		if _, err := stmt.ExecContext(ctx, vals...); err != nil {
			return fmt.Errorf("restore: insert %s: %w", table, err)
		}
	}
	return src.Err()
}

func pgHasColumn(columns []pgColumn, name string) bool {
	for _, column := range columns {
		if column.Name == name {
			return true
		}
	}
	return false
}

func sqliteColumns(ctx context.Context, sdb *sql.DB, table string) ([]string, error) {
	rows, err := sdb.QueryContext(ctx, `PRAGMA table_info(`+quoteIdent(table)+`)`)
	if err != nil {
		return nil, fmt.Errorf("restore: list snapshot columns %s: %w", table, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// coerceForPostgres converts a value read from the SQLite snapshot into a
// driver value matching the target Postgres column type.
func coerceForPostgres(v any, pgType string) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch pgType {
	case "text", "character varying", "character", "json", "jsonb":
		switch t := v.(type) {
		case string:
			return t, nil
		case []byte:
			return string(t), nil
		case int64:
			return strconv.FormatInt(t, 10), nil
		case float64:
			return strconv.FormatFloat(t, 'g', -1, 64), nil
		case bool:
			return strconv.FormatBool(t), nil
		}
	case "integer", "bigint", "smallint":
		switch t := v.(type) {
		case int64:
			return t, nil
		case float64:
			return int64(t), nil
		case string:
			n, err := strconv.ParseInt(t, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("cannot coerce %q to integer: %v", t, err)
			}
			return n, nil
		case []byte:
			n, err := strconv.ParseInt(string(t), 10, 64)
			if err != nil {
				return nil, fmt.Errorf("cannot coerce %q to integer: %v", string(t), err)
			}
			return n, nil
		}
	case "real", "double precision", "numeric":
		switch t := v.(type) {
		case float64:
			return t, nil
		case int64:
			return float64(t), nil
		case string:
			f, err := strconv.ParseFloat(t, 64)
			if err != nil {
				return nil, fmt.Errorf("cannot coerce %q to float: %v", t, err)
			}
			return f, nil
		case []byte:
			f, err := strconv.ParseFloat(string(t), 64)
			if err != nil {
				return nil, fmt.Errorf("cannot coerce %q to float: %v", string(t), err)
			}
			return f, nil
		}
	case "bytea":
		switch t := v.(type) {
		case []byte:
			return t, nil
		case string:
			return []byte(t), nil
		}
	case "boolean":
		switch t := v.(type) {
		case bool:
			return t, nil
		case int64:
			return t != 0, nil
		case string:
			return t == "true" || t == "1", nil
		}
	}
	// Unknown target type: pass through and let the driver try.
	return v, nil
}

// ---------------------------------------------------------------------------
// small helpers
// ---------------------------------------------------------------------------

func containsStr(ss []string, want string) bool {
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

// quoteIdent quotes s as a SQL identifier (SQLite and Postgres share the
// double-quote convention).
func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}
