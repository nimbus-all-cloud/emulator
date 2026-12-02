// Package pods implements shared/remote state pods and workspace locking
// (SPEC-PHASE2 §2). A pod is a named snapshot of the full emulator state,
// stored in the state DB itself so it is shared by every replica on a shared
// Postgres. Pods are captured as gzipped, self-contained SQLite database
// images (VACUUM INTO on SQLite; per-table row export on Postgres), so a pod
// file is portable between dialects and downloadable/uploadable as-is.
//
// Load replaces the live state with a pod's contents. It is guarded by a
// caller-held workspace lock (X-Nimbus-Owner header, 409 on conflict) with an
// administrative ?force=true bypass, and serialized through a single-flight
// mutex. RBAC binding for "force" lands with the auth feature; in Phase 2 it
// is a plain query flag (see INTEGRATION.md).
package pods

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/auth"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// OwnerHeader carries the lock-owner identity on load/unlock requests.
const OwnerHeader = "X-Nimbus-Owner"

// maxPodBytes caps uploaded pod blobs (256 MiB of gzipped state).
const maxPodBytes = 256 << 20

// defaultLockTTL is applied when a lock request omits ttl_s.
const defaultLockTTL = 300 * time.Second

// Migrations returns the pods schema migrations (prefix "pods/"). The blob
// column type is dialect-specific: BLOB on SQLite, BYTEA on Postgres.
func Migrations(dialect string) []db.Migration {
	blobType := "BLOB"
	if dialect == db.DialectPostgres {
		blobType = "BYTEA"
	}
	return []db.Migration{
		{
			Name: "pods/001_init",
			SQL: fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS pods (
	name        TEXT PRIMARY KEY,
	description TEXT NOT NULL DEFAULT '',
	size_bytes  INTEGER NOT NULL DEFAULT 0,
	blob        %s NOT NULL,
	created_at  TEXT NOT NULL,
	updated_at  TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS pod_locks (
	name        TEXT PRIMARY KEY,
	owner       TEXT NOT NULL,
	acquired_at TEXT NOT NULL,
	expires_at  TEXT NOT NULL
);
`, blobType),
		},
		{
			Name:        "pods/002_workspace_versions",
			Maintenance: true,
			Apply:       applyWorkspacePodMigration,
		},
	}
}

func applyWorkspacePodMigration(st *db.Store, tx *sql.Tx) error {
	blobType := "BLOB"
	if st.Dialect() == db.DialectPostgres {
		blobType = "BYTEA"
		statements := []string{
			`SELECT pg_advisory_xact_lock(564922041)`,
			`ALTER TABLE pods ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default'`,
			`ALTER TABLE pods ADD COLUMN current_version INTEGER NOT NULL DEFAULT 1`,
			`ALTER TABLE pods DROP CONSTRAINT pods_pkey`,
			`ALTER TABLE pods ADD PRIMARY KEY(workspace,name)`,
			`ALTER TABLE pod_locks ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default'`,
			`ALTER TABLE pod_locks DROP CONSTRAINT pod_locks_pkey`,
			`ALTER TABLE pod_locks ADD PRIMARY KEY(workspace,name)`,
			fmt.Sprintf(`CREATE TABLE pod_versions (workspace TEXT NOT NULL,name TEXT NOT NULL,version INTEGER NOT NULL,description TEXT NOT NULL DEFAULT '',size_bytes INTEGER NOT NULL DEFAULT 0,blob %s NOT NULL,created_by TEXT NOT NULL DEFAULT '',created_at TEXT NOT NULL,PRIMARY KEY(workspace,name,version))`, blobType),
			`INSERT INTO pod_versions(workspace,name,version,description,size_bytes,blob,created_by,created_at) SELECT workspace,name,1,description,size_bytes,blob,'migration',created_at FROM pods`,
		}
		for _, statement := range statements {
			if _, err := tx.Exec(statement); err != nil {
				return err
			}
		}
		return nil
	}
	statements := []string{
		`ALTER TABLE pods RENAME TO pods_pre_workspace`,
		fmt.Sprintf(`CREATE TABLE pods (workspace TEXT NOT NULL DEFAULT 'default',name TEXT NOT NULL,description TEXT NOT NULL DEFAULT '',size_bytes INTEGER NOT NULL DEFAULT 0,blob %s NOT NULL,current_version INTEGER NOT NULL DEFAULT 1,created_at TEXT NOT NULL,updated_at TEXT NOT NULL,PRIMARY KEY(workspace,name))`, blobType),
		`INSERT INTO pods(workspace,name,description,size_bytes,blob,current_version,created_at,updated_at) SELECT 'default',name,description,size_bytes,blob,1,created_at,updated_at FROM pods_pre_workspace`,
		`DROP TABLE pods_pre_workspace`,
		`ALTER TABLE pod_locks RENAME TO pod_locks_pre_workspace`,
		`CREATE TABLE pod_locks (workspace TEXT NOT NULL DEFAULT 'default',name TEXT NOT NULL,owner TEXT NOT NULL,acquired_at TEXT NOT NULL,expires_at TEXT NOT NULL,PRIMARY KEY(workspace,name))`,
		`INSERT INTO pod_locks(workspace,name,owner,acquired_at,expires_at) SELECT 'default',name,owner,acquired_at,expires_at FROM pod_locks_pre_workspace`,
		`DROP TABLE pod_locks_pre_workspace`,
		fmt.Sprintf(`CREATE TABLE pod_versions (workspace TEXT NOT NULL,name TEXT NOT NULL,version INTEGER NOT NULL,description TEXT NOT NULL DEFAULT '',size_bytes INTEGER NOT NULL DEFAULT 0,blob %s NOT NULL,created_by TEXT NOT NULL DEFAULT '',created_at TEXT NOT NULL,PRIMARY KEY(workspace,name,version))`, blobType),
		`INSERT INTO pod_versions(workspace,name,version,description,size_bytes,blob,created_by,created_at) SELECT workspace,name,1,description,size_bytes,blob,'migration',created_at FROM pods`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil {
			return err
		}
	}
	return nil
}

// Lock describes a held workspace lock.
type Lock struct {
	Workspace  string `json:"workspace"`
	Name       string `json:"name"`
	Owner      string `json:"owner"`
	AcquiredAt string `json:"acquired_at"`
	ExpiresAt  string `json:"expires_at"`
}

// Pod is the API view of a stored snapshot (blob omitted).
type Pod struct {
	Workspace   string `json:"workspace"`
	Version     int    `json:"version"`
	Name        string `json:"name"`
	Description string `json:"description"`
	SizeBytes   int64  `json:"size_bytes"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
	Locked      bool   `json:"locked"`
	Lock        *Lock  `json:"lock,omitempty"`
}

// Server serves the /api/v1/pods endpoints against a store whose pods
// migrations have been applied.
type Server struct {
	store *db.Store
	// loadMu single-flights state restores: a load replaces every table, so
	// concurrent loads must serialize.
	loadMu sync.Mutex
}

// RegisterRoutes mounts the pod API (SPEC-PHASE2 §2). Intended to be called
// from internal/app at the PODS marker:
//
//	pods.RegisterRoutes(mux, store)
func RegisterRoutes(mux *http.ServeMux, st *db.Store) *Server {
	s := &Server{store: st}
	mux.HandleFunc("GET /api/v1/pods", s.handleList)
	mux.HandleFunc("POST /api/v1/pods", s.handleSave)
	mux.HandleFunc("GET /api/v1/pods/{name}", s.handleDownload)
	mux.HandleFunc("PUT /api/v1/pods/{name}", s.handleUpload)
	mux.HandleFunc("DELETE /api/v1/pods/{name}", s.handleDelete)
	mux.HandleFunc("POST /api/v1/pods/{name}/load", s.handleLoad)
	mux.HandleFunc("POST /api/v1/pods/{name}/lock", s.handleLock)
	mux.HandleFunc("DELETE /api/v1/pods/{name}/lock", s.handleUnlock)
	return s
}

// now returns an operational wall-clock timestamp. Pod versions and lock
// expiry must not pause when an emulated workspace clock is frozen.
func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// handleList serves GET /api/v1/pods: all pods with lock status.
func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	workspace := workspacectx.From(r.Context())
	rows, err := s.store.DB().Query(s.store.Rebind(`SELECT workspace, name, current_version, description, size_bytes, created_at, updated_at
		FROM pods WHERE workspace = ? ORDER BY name`), workspace)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list pods: "+err.Error())
		return
	}
	defer rows.Close()
	out := []Pod{}
	for rows.Next() {
		var p Pod
		if err := rows.Scan(&p.Workspace, &p.Name, &p.Version, &p.Description, &p.SizeBytes, &p.CreatedAt, &p.UpdatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, "list pods: "+err.Error())
			return
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "list pods: "+err.Error())
		return
	}
	for i := range out {
		if lk := s.currentLock(r, out[i].Name); lk != nil {
			out[i].Locked = true
			out[i].Lock = lk
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"pods": out})
}

// saveRequest is the POST /api/v1/pods body.
type saveRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// handleSave serves POST /api/v1/pods: snapshot the CURRENT live state into
// a named pod (created or overwritten).
func (s *Server) handleSave(w http.ResponseWriter, r *http.Request) {
	var req saveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "decode body: "+err.Error())
		return
	}
	if err := validateName(req.Name); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	blob, err := s.capture(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "snapshot: "+err.Error())
		return
	}
	p, created, err := s.putPod(r.Context(), req.Name, req.Description, requestOwner(r), blob)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, p)
}

// handleDownload serves GET /api/v1/pods/{name}: the raw snapshot blob
// (gzipped SQLite image) as a downloadable attachment.
func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	blob, err := s.podBlob(r.Context(), name, queryVersion(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if blob == nil {
		writeError(w, http.StatusNotFound, "pod "+strconv.Quote(name)+" not found")
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.db.gz"`, name))
	w.Header().Set("Content-Length", strconv.Itoa(len(blob)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(blob)
}

// handleUpload serves PUT /api/v1/pods/{name}: store an uploaded snapshot
// blob as a new/updated pod (the `push` path).
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := validateName(name); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	blob, err := readLimited(r, maxPodBytes)
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, err.Error())
		return
	}
	if err := validateSnapshot(blob); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	desc := r.URL.Query().Get("description")
	p, created, err := s.putPod(r.Context(), name, desc, requestOwner(r), blob)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, p)
}

// handleDelete serves DELETE /api/v1/pods/{name}: remove the pod and any
// lock on it.
func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	workspace := workspacectx.From(r.Context())
	res, err := s.store.DB().Exec(s.store.Rebind(`DELETE FROM pods WHERE workspace = ? AND name = ?`), workspace, name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "delete pod: "+err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusNotFound, "pod "+strconv.Quote(name)+" not found")
		return
	}
	_, _ = s.store.DB().Exec(s.store.Rebind(`DELETE FROM pod_locks WHERE workspace = ? AND name = ?`), workspace, name)
	_, _ = s.store.DB().Exec(s.store.Rebind(`DELETE FROM pod_versions WHERE workspace = ? AND name = ?`), workspace, name)
	w.WriteHeader(http.StatusNoContent)
}

// handleLoad serves POST /api/v1/pods/{name}/load: restore the pod into the
// live state. Requires the caller to hold the pod lock (X-Nimbus-Owner
// header); ?force=true bypasses the lock check (Phase-2 admin escape hatch,
// to be bound to the admin role by the auth feature). Restores are
// single-flighted.
func (s *Server) handleLoad(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	force := r.URL.Query().Get("force") == "true"
	owner := requestOwner(r)
	if force && !forceAllowed(r) {
		writeError(w, http.StatusForbidden, "force load requires the admin role")
		return
	}
	if !force {
		lk := s.currentLock(r, name)
		switch {
		case lk == nil:
			writeError(w, http.StatusConflict, "pod "+strconv.Quote(name)+
				" is not locked; acquire the lock first (POST /api/v1/pods/"+name+"/lock) or use ?force=true")
			return
		case lk.Owner != owner:
			writeError(w, http.StatusConflict, "pod "+strconv.Quote(name)+
				" is locked by "+strconv.Quote(lk.Owner))
			return
		}
	}

	s.loadMu.Lock()
	defer s.loadMu.Unlock()

	blob, err := s.podBlob(r.Context(), name, queryVersion(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if blob == nil {
		writeError(w, http.StatusNotFound, "pod "+strconv.Quote(name)+" not found")
		return
	}
	if err := s.restore(r.Context(), blob); err != nil {
		writeError(w, http.StatusInternalServerError, "restore: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"loaded": name,
		"forced": force,
	})
}

// lockRequest is the POST /api/v1/pods/{name}/lock body.
type lockRequest struct {
	Owner string  `json:"owner"`
	TTLS  float64 `json:"ttl_s"`
}

// handleLock serves POST /api/v1/pods/{name}/lock: acquire (or extend, when
// re-locked by the same owner) the workspace lock. 409 when held by another
// owner and not expired.
func (s *Server) handleLock(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req lockRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req) // empty body is fine
	}
	if req.Owner == "" {
		req.Owner = requestOwner(r)
	} else if principal := auth.PrincipalFrom(r); principal != nil {
		req.Owner = requestOwner(r)
	}
	if req.Owner == "" {
		writeError(w, http.StatusBadRequest, "lock requires an owner (body field \"owner\" or "+OwnerHeader+" header)")
		return
	}
	ttl := defaultLockTTL
	if req.TTLS != 0 {
		ttl = time.Duration(req.TTLS * float64(time.Second))
	}
	if lk := s.currentLock(r, name); lk != nil && lk.Owner != req.Owner {
		writeError(w, http.StatusConflict, "pod "+strconv.Quote(name)+
			" is locked by "+strconv.Quote(lk.Owner)+" until "+lk.ExpiresAt)
		return
	}
	acquired := time.Now().UTC()
	lk := &Lock{
		Workspace:  workspacectx.From(r.Context()),
		Name:       name,
		Owner:      req.Owner,
		AcquiredAt: acquired.Format(time.RFC3339Nano),
		ExpiresAt:  acquired.Add(ttl).Format(time.RFC3339Nano),
	}
	_, err := s.store.DB().Exec(s.store.Rebind(`
		INSERT INTO pod_locks (workspace, name, owner, acquired_at, expires_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(workspace,name) DO UPDATE SET owner=excluded.owner,
			acquired_at=excluded.acquired_at, expires_at=excluded.expires_at`),
		lk.Workspace, lk.Name, lk.Owner, lk.AcquiredAt, lk.ExpiresAt)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "acquire lock: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, lk)
}

// handleUnlock serves DELETE /api/v1/pods/{name}/lock: release the lock.
// Allowed for the lock owner (X-Nimbus-Owner) or with ?force=true.
func (s *Server) handleUnlock(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	force := r.URL.Query().Get("force") == "true"
	owner := requestOwner(r)
	if force && !forceAllowed(r) {
		writeError(w, http.StatusForbidden, "force unlock requires the admin role")
		return
	}
	lk := s.currentLock(r, name)
	if lk == nil {
		writeError(w, http.StatusNotFound, "pod "+strconv.Quote(name)+" is not locked")
		return
	}
	if !force && lk.Owner != owner {
		writeError(w, http.StatusConflict, "pod "+strconv.Quote(name)+
			" is locked by "+strconv.Quote(lk.Owner)+"; pass "+OwnerHeader+" or ?force=true")
		return
	}
	if _, err := s.store.DB().Exec(s.store.Rebind(`DELETE FROM pod_locks WHERE workspace = ? AND name = ?`), workspacectx.From(r.Context()), name); err != nil {
		writeError(w, http.StatusInternalServerError, "release lock: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// currentLock returns the live lock for name, lazily expiring stale rows.
func (s *Server) currentLock(r *http.Request, name string) *Lock {
	row := s.store.DB().QueryRowContext(r.Context(), s.store.Rebind(
		`SELECT workspace, owner, acquired_at, expires_at FROM pod_locks WHERE workspace = ? AND name = ?`), workspacectx.From(r.Context()), name)
	var lk Lock
	lk.Name = name
	if err := row.Scan(&lk.Workspace, &lk.Owner, &lk.AcquiredAt, &lk.ExpiresAt); err != nil {
		return nil // absent or unreadable: treated as unlocked
	}
	exp, err := time.Parse(time.RFC3339Nano, lk.ExpiresAt)
	if err != nil || !exp.After(time.Now().UTC()) {
		_, _ = s.store.DB().ExecContext(r.Context(), s.store.Rebind(
			`DELETE FROM pod_locks WHERE workspace = ? AND name = ?`), workspacectx.From(r.Context()), name)
		return nil
	}
	return &lk
}

// putPod upserts the blob under name; reports whether the pod was created.
func (s *Server) putPod(ctx context.Context, name, description, createdBy string, blob []byte) (*Pod, bool, error) {
	workspace := workspacectx.From(ctx)
	ts := now()
	var createdAt string
	var previousVersion int
	row := s.store.DB().QueryRow(s.store.Rebind(`SELECT created_at, current_version FROM pods WHERE workspace = ? AND name = ?`), workspace, name)
	created := row.Scan(&createdAt, &previousVersion) != nil
	if created {
		createdAt = ts
	}
	if description == "" && !created {
		// Keep the previous description on blob-only updates.
		_ = s.store.DB().QueryRow(s.store.Rebind(`SELECT description FROM pods WHERE workspace = ? AND name = ?`), workspace, name).Scan(&description)
	}
	version := previousVersion + 1
	if created {
		version = 1
	}
	tx, err := s.store.DB().Begin()
	if err != nil {
		return nil, false, err
	}
	if _, err := tx.Exec(s.store.Rebind(`INSERT INTO pod_versions(workspace,name,version,description,size_bytes,blob,created_by,created_at) VALUES (?,?,?,?,?,?,?,?)`), workspace, name, version, description, len(blob), blob, createdBy, ts); err != nil {
		tx.Rollback()
		return nil, false, fmt.Errorf("store pod version %s@%d: %w", name, version, err)
	}
	_, err = tx.Exec(s.store.Rebind(`
		INSERT INTO pods (workspace, name, description, size_bytes, blob, current_version, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(workspace,name) DO UPDATE SET description=excluded.description,
			size_bytes=excluded.size_bytes, blob=excluded.blob, current_version=excluded.current_version, updated_at=excluded.updated_at`),
		workspace, name, description, len(blob), blob, version, createdAt, ts)
	if err != nil {
		tx.Rollback()
		return nil, false, fmt.Errorf("store pod %s: %w", name, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return &Pod{
		Workspace: workspace, Name: name, Version: version, Description: description, SizeBytes: int64(len(blob)),
		CreatedAt: createdAt, UpdatedAt: ts,
	}, created, nil
}

// podBlob returns the stored blob, or nil when the pod does not exist.
func (s *Server) podBlob(ctx context.Context, name string, version int) ([]byte, error) {
	workspace := workspacectx.From(ctx)
	query := `SELECT blob FROM pods WHERE workspace = ? AND name = ?`
	args := []any{workspace, name}
	if version > 0 {
		query = `SELECT blob FROM pod_versions WHERE workspace = ? AND name = ? AND version = ?`
		args = append(args, version)
	}
	row := s.store.DB().QueryRow(s.store.Rebind(query), args...)
	var blob []byte
	if err := row.Scan(&blob); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return blob, nil
}

func queryVersion(r *http.Request) int {
	version, _ := strconv.Atoi(r.URL.Query().Get("version"))
	return version
}

func requestOwner(r *http.Request) string {
	if principal := auth.PrincipalFrom(r); principal != nil {
		if principal.Username != "" {
			return principal.Username
		}
		if principal.TokenName != "" {
			return "token:" + principal.TokenName
		}
	}
	return r.Header.Get(OwnerHeader)
}

func forceAllowed(r *http.Request) bool {
	principal := auth.PrincipalFrom(r)
	return principal == nil || principal.Role == auth.RoleAdmin
}

// validateName rejects empty/overlong pod names and path separators.
func validateName(name string) error {
	if name == "" {
		return fmt.Errorf("pod name is required")
	}
	if len(name) > 128 {
		return fmt.Errorf("pod name too long (max 128 chars)")
	}
	for _, c := range name {
		if c == '/' || c == '\\' || c == 0 {
			return fmt.Errorf("pod name %q contains an illegal character", name)
		}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
