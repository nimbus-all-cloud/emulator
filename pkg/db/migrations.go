package db

import (
	"database/sql"
	"fmt"
)

// Core migration names, owned by internal/db (SPEC §4.3, §8.1).
const (
	migResources      = "core/001_resources"
	migAuditLogs      = "core/002_audit_logs"
	migAPIRequests    = "core/003_api_requests"
	migServiceConfig  = "core/004_service_config"
	migSettings       = "core/005_settings"
	migResourceLinks  = "core/006_resource_links"
	migWorkspaceScope = "core/007_workspace_scope"
)

var coreMigrationNames = []string{
	migResources, migAuditLogs, migAPIRequests, migServiceConfig, migSettings, migResourceLinks, migWorkspaceScope,
}

// coreMigrations returns the core table DDL with dialect-specific
// auto-increment clauses (SPEC §4.3, §8.1). All column types are
// TEXT/INTEGER/REAL so the same SQL runs on SQLite and Postgres.
func coreMigrations(dialect string) []Migration {
	autoID := "INTEGER PRIMARY KEY AUTOINCREMENT"
	if dialect == DialectPostgres {
		autoID = "SERIAL PRIMARY KEY"
	}
	return []Migration{
		{
			Name: migResources,
			SQL: `
CREATE TABLE IF NOT EXISTS resources (
	id          TEXT PRIMARY KEY,
	provider    TEXT NOT NULL,
	service     TEXT NOT NULL,
	type        TEXT NOT NULL,
	name        TEXT NOT NULL,
	region      TEXT NOT NULL DEFAULT '',
	attributes  TEXT NOT NULL DEFAULT '{}',
	cost_monthly REAL NOT NULL DEFAULT 0,
	created_at  TEXT NOT NULL,
	updated_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_resources_provider_service ON resources(provider, service);
`,
		},
		{
			Name: migAuditLogs,
			SQL: fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS audit_logs (
	id        %s,
	ts        TEXT NOT NULL,
	provider  TEXT NOT NULL DEFAULT '',
	service   TEXT NOT NULL DEFAULT '',
	action    TEXT NOT NULL DEFAULT '',
	principal TEXT NOT NULL DEFAULT '',
	detail    TEXT NOT NULL DEFAULT '',
	status    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_audit_logs_ts ON audit_logs(ts);
`, autoID),
		},
		{
			Name: migAPIRequests,
			SQL: fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS api_requests (
	id           %s,
	ts           TEXT NOT NULL,
	provider     TEXT NOT NULL DEFAULT '',
	service      TEXT NOT NULL DEFAULT '',
	method       TEXT NOT NULL DEFAULT '',
	path         TEXT NOT NULL DEFAULT '',
	status       INTEGER NOT NULL DEFAULT 0,
	latency_ms   INTEGER NOT NULL DEFAULT 0,
	principal    TEXT NOT NULL DEFAULT '',
	request_body  TEXT NOT NULL DEFAULT '',
	response_body TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_api_requests_ts ON api_requests(ts);
`, autoID),
		},
		{
			Name: migServiceConfig,
			SQL: `
CREATE TABLE IF NOT EXISTS service_config (
	provider TEXT NOT NULL,
	service  TEXT NOT NULL,
	enabled  INTEGER NOT NULL DEFAULT 1,
	config   TEXT NOT NULL DEFAULT '{}',
	PRIMARY KEY (provider, service)
);
`,
		},
		{
			Name: migSettings,
			SQL: `
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL DEFAULT ''
);
`,
		},
		{
			Name: migResourceLinks,
			SQL: fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS resource_links (
	id         %s,
	from_id    TEXT NOT NULL,
	to_id      TEXT NOT NULL,
	link_type  TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_resource_links_from ON resource_links(from_id);
`, autoID),
		},
		{
			Name:        migWorkspaceScope,
			Maintenance: true,
			Apply:       applyCoreWorkspaceScope,
		},
	}
}

// applyCoreWorkspaceScope upgrades the shared state tables in one
// maintenance transaction. Existing state is assigned to the default
// workspace; resource and service identifiers become workspace-local.
func applyCoreWorkspaceScope(s *Store, tx *sql.Tx) error {
	if s.Dialect() == DialectPostgres {
		return applyPostgresCoreWorkspaceScope(s, tx)
	}
	statements := []string{
		`ALTER TABLE resources RENAME TO resources_pre_workspace`,
		`CREATE TABLE resources (
			workspace TEXT NOT NULL DEFAULT 'default', id TEXT NOT NULL,
			provider TEXT NOT NULL, service TEXT NOT NULL, type TEXT NOT NULL,
			name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '',
			attributes TEXT NOT NULL DEFAULT '{}', cost_monthly REAL NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
			PRIMARY KEY (workspace, id))`,
		`INSERT INTO resources(workspace,id,provider,service,type,name,region,attributes,cost_monthly,created_at,updated_at)
		 SELECT 'default',id,provider,service,type,name,region,attributes,cost_monthly,created_at,updated_at FROM resources_pre_workspace`,
		`DROP TABLE resources_pre_workspace`,
		`CREATE INDEX idx_resources_provider_service ON resources(workspace,provider,service)`,
		`ALTER TABLE service_config RENAME TO service_config_pre_workspace`,
		`CREATE TABLE service_config (
			workspace TEXT NOT NULL DEFAULT 'default', provider TEXT NOT NULL,
			service TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 1,
			config TEXT NOT NULL DEFAULT '{}', PRIMARY KEY (workspace,provider,service))`,
		`INSERT INTO service_config(workspace,provider,service,enabled,config)
		 SELECT 'default',provider,service,enabled,config FROM service_config_pre_workspace`,
		`DROP TABLE service_config_pre_workspace`,
		`ALTER TABLE audit_logs ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default'`,
		`ALTER TABLE audit_logs ADD COLUMN session_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE audit_logs ADD COLUMN request_id TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX idx_audit_logs_workspace_ts ON audit_logs(workspace,ts)`,
		`ALTER TABLE api_requests ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default'`,
		`ALTER TABLE api_requests ADD COLUMN session_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE api_requests ADD COLUMN request_id TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX idx_api_requests_workspace_ts ON api_requests(workspace,ts)`,
		`ALTER TABLE resource_links ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default'`,
		`CREATE INDEX idx_resource_links_workspace_from ON resource_links(workspace,from_id)`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil {
			return err
		}
	}
	return nil
}

func applyPostgresCoreWorkspaceScope(s *Store, tx *sql.Tx) error {
	statements := []string{
		`SELECT pg_advisory_xact_lock(564922040)`,
		`ALTER TABLE resources ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default'`,
		`ALTER TABLE resources DROP CONSTRAINT resources_pkey`,
		`ALTER TABLE resources ADD PRIMARY KEY (workspace,id)`,
		`DROP INDEX IF EXISTS idx_resources_provider_service`,
		`CREATE INDEX idx_resources_provider_service ON resources(workspace,provider,service)`,
		`ALTER TABLE service_config ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default'`,
		`ALTER TABLE service_config DROP CONSTRAINT service_config_pkey`,
		`ALTER TABLE service_config ADD PRIMARY KEY (workspace,provider,service)`,
		`ALTER TABLE audit_logs ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default'`,
		`ALTER TABLE audit_logs ADD COLUMN session_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE audit_logs ADD COLUMN request_id TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX idx_audit_logs_workspace_ts ON audit_logs(workspace,ts)`,
		`ALTER TABLE api_requests ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default'`,
		`ALTER TABLE api_requests ADD COLUMN session_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE api_requests ADD COLUMN request_id TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX idx_api_requests_workspace_ts ON api_requests(workspace,ts)`,
		`ALTER TABLE resource_links ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default'`,
		`CREATE INDEX idx_resource_links_workspace_from ON resource_links(workspace,from_id)`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil {
			return err
		}
	}
	return nil
}
