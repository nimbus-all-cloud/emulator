// Package workspaces owns named Nimbus workspace metadata, membership, and
// per-service permissions. Provider state remains in the provider tables;
// this package is the authorization/control-plane source of truth.
package workspaces

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const (
	RoleAdmin     = "admin"
	RoleDeveloper = "developer"
	RoleViewer    = "viewer"
)

var ErrDefaultWorkspace = errors.New("the default workspace cannot be deleted")

// ErrWorkspaceLimit reports that a signed named-workspace cap was reached.
// It is returned from the same transaction that would insert the workspace.
var ErrWorkspaceLimit = errors.New("named workspace license limit reached")

// Migrations creates workspace metadata. Existing provider/core data is moved
// to "default" by core/007_workspace_scope before these tables are populated.
func Migrations() []db.Migration {
	return []db.Migration{{
		Name: "workspaces/001_metadata",
		SQL: `
CREATE TABLE IF NOT EXISTS workspaces (
  name TEXT PRIMARY KEY,
  display_name TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  owner TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS workspace_members (
  workspace TEXT NOT NULL,
  username TEXT NOT NULL,
  role TEXT NOT NULL DEFAULT 'viewer',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (workspace, username)
);
CREATE INDEX IF NOT EXISTS idx_workspace_members_username ON workspace_members(username, workspace);
CREATE TABLE IF NOT EXISTS workspace_service_permissions (
  workspace TEXT NOT NULL,
  provider TEXT NOT NULL,
  service TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (workspace, provider, service)
);
INSERT INTO workspaces(name, display_name, description, owner, created_at, updated_at)
VALUES ('default', 'Default', 'Backward-compatible default workspace', '', '1970-01-01T00:00:00Z', '1970-01-01T00:00:00Z')
ON CONFLICT(name) DO NOTHING;
`,
	}, {
		Name:        "workspaces/002_provider_state_scope",
		Maintenance: true,
		Apply:       scopeProviderTables,
	}}
}

type Workspace struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
	Owner       string `json:"owner"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
	Role        string `json:"role,omitempty"`
}

type Member struct {
	Username  string `json:"username"`
	Role      string `json:"role"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type ServicePermission struct {
	Provider  string `json:"provider"`
	Service   string `json:"service"`
	Enabled   bool   `json:"enabled"`
	UpdatedAt string `json:"updated_at"`
}

type Manager struct{ st *db.Store }

func New(st *db.Store) *Manager { return &Manager{st: st} }

func timestamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func validRole(role string) bool {
	return role == RoleAdmin || role == RoleDeveloper || role == RoleViewer
}

func (m *Manager) Exists(name string) (bool, error) {
	var n int
	err := m.st.DB().QueryRow(m.st.Rebind(`SELECT COUNT(*) FROM workspaces WHERE name = ?`), name).Scan(&n)
	return n > 0, err
}

func (m *Manager) Get(name string) (*Workspace, error) {
	var w Workspace
	err := m.st.DB().QueryRow(m.st.Rebind(`SELECT name, display_name, description, owner, created_at, updated_at FROM workspaces WHERE name = ?`), name).
		Scan(&w.Name, &w.DisplayName, &w.Description, &w.Owner, &w.CreatedAt, &w.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &w, err
}

// List returns every workspace for admins and only memberships for other
// users. The default workspace is visible to all authenticated users so old
// installations remain usable immediately after migration.
func (m *Manager) List(username string, admin bool) ([]Workspace, error) {
	q := `SELECT w.name, w.display_name, w.description, w.owner, w.created_at, w.updated_at, COALESCE(m.role,'')
              FROM workspaces w LEFT JOIN workspace_members m ON m.workspace=w.name AND m.username=?`
	args := []any{username}
	if !admin {
		q += ` WHERE m.username IS NOT NULL OR w.name='default'`
	}
	q += ` ORDER BY w.name`
	rows, err := m.st.DB().Query(m.st.Rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Workspace{}
	for rows.Next() {
		var w Workspace
		if err := rows.Scan(&w.Name, &w.DisplayName, &w.Description, &w.Owner, &w.CreatedAt, &w.UpdatedAt, &w.Role); err != nil {
			return nil, err
		}
		if w.Name == workspacectx.DefaultName && w.Role == "" {
			w.Role = RoleDeveloper
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (m *Manager) Create(name, displayName, description, owner string) (*Workspace, error) {
	return m.CreateWithLimit(name, displayName, description, owner, 0)
}

// CreateWithLimit creates a workspace while atomically enforcing maxNamed.
// A no-op update on the permanent default row serializes the count and insert
// across SQLite connections and PostgreSQL replicas. Zero disables the cap.
func (m *Manager) CreateWithLimit(name, displayName, description, owner string, maxNamed int) (*Workspace, error) {
	name = strings.TrimSpace(name)
	if err := workspacectx.Validate(name); err != nil {
		return nil, err
	}
	if displayName == "" {
		displayName = name
	}
	now := timestamp()
	tx, err := m.st.DB().Begin()
	if err != nil {
		return nil, err
	}
	if maxNamed > 0 {
		if _, err = tx.Exec(m.st.Rebind(`UPDATE workspaces SET updated_at=updated_at WHERE name=?`), workspacectx.DefaultName); err != nil {
			tx.Rollback()
			return nil, err
		}
		var currentNamed int
		if err = tx.QueryRow(`SELECT COUNT(*) FROM workspaces WHERE name <> 'default'`).Scan(&currentNamed); err != nil {
			tx.Rollback()
			return nil, err
		}
		if currentNamed >= maxNamed {
			tx.Rollback()
			return nil, ErrWorkspaceLimit
		}
	}
	if _, err = tx.Exec(m.st.Rebind(`INSERT INTO workspaces(name,display_name,description,owner,created_at,updated_at) VALUES (?,?,?,?,?,?)`), name, displayName, description, owner, now, now); err != nil {
		tx.Rollback()
		return nil, err
	}
	if owner != "" {
		if _, err = tx.Exec(m.st.Rebind(`INSERT INTO workspace_members(workspace,username,role,created_at,updated_at) VALUES (?,?,?,?,?)`), name, owner, RoleAdmin, now, now); err != nil {
			tx.Rollback()
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return m.Get(name)
}

func (m *Manager) Update(name, displayName, description string) (*Workspace, error) {
	res, err := m.st.DB().Exec(m.st.Rebind(`UPDATE workspaces SET display_name=?, description=?, updated_at=? WHERE name=?`), displayName, description, timestamp(), name)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, sql.ErrNoRows
	}
	return m.Get(name)
}

func (m *Manager) Delete(name string) error {
	if name == workspacectx.DefaultName {
		return ErrDefaultWorkspace
	}
	tx, err := m.st.DB().Begin()
	if err != nil {
		return err
	}
	stateTables := append([]string{}, providerStateTables...)
	stateTables = append(stateTables,
		"pods", "pod_locks", "pod_versions",
		"chaos_rules", "chaos_clock", "auth_tokens", "cluster_events",
		"governance_quotas", "governance_locks", "governance_usage_daily",
		"governance_rate_windows", "governance_resource_events",
		"governance_siem_deliveries", "governance_siem_sinks", "governance_retention_runs",
		"fidelity_diffs", "fidelity_replay_runs", "fidelity_interactions", "fidelity_captures",
		"fidelity_replica_resources", "fidelity_replication_runs", "fidelity_replication_sources",
	)
	for _, table := range stateTables {
		if _, err := tx.Exec(m.st.Rebind(`DELETE FROM `+quote(table)+` WHERE workspace=?`), name); err != nil {
			tx.Rollback()
			return fmt.Errorf("delete workspace state from %s: %w", table, err)
		}
	}
	for _, q := range []string{
		`DELETE FROM workspace_service_permissions WHERE workspace=?`,
		`DELETE FROM workspace_members WHERE workspace=?`,
		`DELETE FROM service_config WHERE workspace=?`,
		`DELETE FROM resource_links WHERE workspace=?`,
		`DELETE FROM api_requests WHERE workspace=?`,
		`DELETE FROM audit_logs WHERE workspace=?`,
		`DELETE FROM resources WHERE workspace=?`,
	} {
		if _, err := tx.Exec(m.st.Rebind(q), name); err != nil {
			tx.Rollback()
			return err
		}
	}
	res, err := tx.Exec(m.st.Rebind(`DELETE FROM workspaces WHERE name=?`), name)
	if err != nil {
		tx.Rollback()
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		tx.Rollback()
		return sql.ErrNoRows
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	m.st.SetWorkspaceClock(name, nil)
	return nil
}

func (m *Manager) Role(name, username string) (string, error) {
	var role string
	err := m.st.DB().QueryRow(m.st.Rebind(`SELECT role FROM workspace_members WHERE workspace=? AND username=?`), name, username).Scan(&role)
	if err == sql.ErrNoRows && name == workspacectx.DefaultName {
		return RoleDeveloper, nil
	}
	return role, err
}

func (m *Manager) Members(name string) ([]Member, error) {
	rows, err := m.st.DB().Query(m.st.Rebind(`SELECT username,role,created_at,updated_at FROM workspace_members WHERE workspace=? ORDER BY username`), name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var member Member
		if err := rows.Scan(&member.Username, &member.Role, &member.CreatedAt, &member.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, member)
	}
	return out, rows.Err()
}

func (m *Manager) PutMember(name, username, role string) error {
	if !validRole(role) {
		return fmt.Errorf("invalid workspace role %q", role)
	}
	now := timestamp()
	_, err := m.st.DB().Exec(m.st.Rebind(`INSERT INTO workspace_members(workspace,username,role,created_at,updated_at)
 VALUES (?,?,?,?,?) ON CONFLICT(workspace,username) DO UPDATE SET role=excluded.role, updated_at=excluded.updated_at`), name, username, role, now, now)
	return err
}

func (m *Manager) DeleteMember(name, username string) error {
	_, err := m.st.DB().Exec(m.st.Rebind(`DELETE FROM workspace_members WHERE workspace=? AND username=?`), name, username)
	return err
}

func (m *Manager) ServiceEnabled(name, provider, service string) (bool, error) {
	var enabled int
	err := m.st.DB().QueryRow(m.st.Rebind(`SELECT enabled FROM workspace_service_permissions WHERE workspace=? AND provider=? AND service=?`), name, provider, service).Scan(&enabled)
	if err == sql.ErrNoRows {
		return true, nil
	}
	return enabled != 0, err
}

func (m *Manager) PutService(name, provider, service string, enabled bool) error {
	v := 0
	if enabled {
		v = 1
	}
	_, err := m.st.DB().Exec(m.st.Rebind(`INSERT INTO workspace_service_permissions(workspace,provider,service,enabled,updated_at)
 VALUES (?,?,?,?,?) ON CONFLICT(workspace,provider,service) DO UPDATE SET enabled=excluded.enabled, updated_at=excluded.updated_at`), name, provider, service, v, timestamp())
	return err
}

func (m *Manager) Services(name string) ([]ServicePermission, error) {
	rows, err := m.st.DB().Query(m.st.Rebind(`SELECT provider,service,enabled,updated_at FROM workspace_service_permissions WHERE workspace=?`), name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ServicePermission{}
	for rows.Next() {
		var p ServicePermission
		var enabled int
		if err := rows.Scan(&p.Provider, &p.Service, &enabled, &p.UpdatedAt); err != nil {
			return nil, err
		}
		p.Enabled = enabled != 0
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Provider+"/"+out[i].Service < out[j].Provider+"/"+out[j].Service })
	return out, rows.Err()
}
