// Package fidelity implements sanitized provider capture/cassettes, isolated
// replay with structural diffs, and normalized live inventory replication.
package fidelity

import "github.com/nimbus-all-cloud/emulator/pkg/db"

// Migrations returns additive SQLite/PostgreSQL-compatible fidelity state.
func Migrations(store *db.Store) []db.Migration {
	return []db.Migration{{Name: "fidelity/001_capture_replay", SQL: `
CREATE TABLE IF NOT EXISTS fidelity_captures (
  workspace TEXT NOT NULL,
  id TEXT NOT NULL,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'recording',
  source TEXT NOT NULL DEFAULT 'emulator',
  provider TEXT NOT NULL DEFAULT '',
  service TEXT NOT NULL DEFAULT '',
  method TEXT NOT NULL DEFAULT '',
  path_pattern TEXT NOT NULL DEFAULT '',
  ignore_json_paths TEXT NOT NULL DEFAULT '[]',
  unordered_json_paths TEXT NOT NULL DEFAULT '[]',
  created_by TEXT NOT NULL DEFAULT '',
  started_at TEXT NOT NULL,
  stopped_at TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL,
  PRIMARY KEY(workspace,id),
  UNIQUE(workspace,name)
);
CREATE INDEX IF NOT EXISTS idx_fidelity_captures_active ON fidelity_captures(workspace,status,provider,service);
CREATE TABLE IF NOT EXISTS fidelity_interactions (
  id ` + store.AutoID() + `,
  workspace TEXT NOT NULL,
  capture_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  source TEXT NOT NULL DEFAULT 'emulator',
  provider TEXT NOT NULL,
  service TEXT NOT NULL,
  method TEXT NOT NULL,
  path TEXT NOT NULL,
  query TEXT NOT NULL DEFAULT '',
  request_headers TEXT NOT NULL DEFAULT '{}',
  request_body TEXT NOT NULL DEFAULT '',
  request_sha256 TEXT NOT NULL DEFAULT '',
  request_size BIGINT NOT NULL DEFAULT 0,
  request_content_type TEXT NOT NULL DEFAULT '',
  request_truncated INTEGER NOT NULL DEFAULT 0,
  request_omitted INTEGER NOT NULL DEFAULT 0,
  response_status INTEGER NOT NULL,
  response_headers TEXT NOT NULL DEFAULT '{}',
  response_body TEXT NOT NULL DEFAULT '',
  response_sha256 TEXT NOT NULL DEFAULT '',
  response_size BIGINT NOT NULL DEFAULT 0,
  response_content_type TEXT NOT NULL DEFAULT '',
  response_truncated INTEGER NOT NULL DEFAULT 0,
  response_omitted INTEGER NOT NULL DEFAULT 0,
  duration_ms BIGINT NOT NULL DEFAULT 0,
  captured_at TEXT NOT NULL,
  UNIQUE(capture_id,seq)
);
CREATE INDEX IF NOT EXISTS idx_fidelity_interactions_capture ON fidelity_interactions(workspace,capture_id,seq);
CREATE TABLE IF NOT EXISTS fidelity_replay_runs (
  workspace TEXT NOT NULL,
  id TEXT NOT NULL,
  capture_id TEXT NOT NULL,
  status TEXT NOT NULL,
  isolated INTEGER NOT NULL DEFAULT 1,
  target_workspace TEXT NOT NULL DEFAULT '',
  total INTEGER NOT NULL DEFAULT 0,
  matched INTEGER NOT NULL DEFAULT 0,
  mismatched INTEGER NOT NULL DEFAULT 0,
  skipped INTEGER NOT NULL DEFAULT 0,
  errors INTEGER NOT NULL DEFAULT 0,
  started_by TEXT NOT NULL DEFAULT '',
  started_at TEXT NOT NULL,
  completed_at TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  PRIMARY KEY(workspace,id)
);
CREATE INDEX IF NOT EXISTS idx_fidelity_replays_capture ON fidelity_replay_runs(workspace,capture_id,started_at);
CREATE TABLE IF NOT EXISTS fidelity_diffs (
  id ` + store.AutoID() + `,
  workspace TEXT NOT NULL,
  run_id TEXT NOT NULL,
  interaction_id BIGINT NOT NULL,
  seq INTEGER NOT NULL,
  outcome TEXT NOT NULL,
  expected_status INTEGER NOT NULL DEFAULT 0,
  actual_status INTEGER NOT NULL DEFAULT 0,
  expected_sha256 TEXT NOT NULL DEFAULT '',
  actual_sha256 TEXT NOT NULL DEFAULT '',
  differences TEXT NOT NULL DEFAULT '[]',
  latency_ms BIGINT NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_fidelity_diffs_run ON fidelity_diffs(workspace,run_id,seq);
`}, {Name: "fidelity/002_replication", SQL: `
CREATE TABLE IF NOT EXISTS fidelity_replication_sources (
  workspace TEXT NOT NULL,
  id TEXT NOT NULL,
  name TEXT NOT NULL,
  provider TEXT NOT NULL DEFAULT '',
  mode TEXT NOT NULL DEFAULT 'push',
  url TEXT NOT NULL DEFAULT '',
  authorization_env TEXT NOT NULL DEFAULT '',
  interval_seconds INTEGER NOT NULL DEFAULT 0,
  prune INTEGER NOT NULL DEFAULT 0,
  conflict_policy TEXT NOT NULL DEFAULT 'skip',
  enabled INTEGER NOT NULL DEFAULT 1,
  attempts INTEGER NOT NULL DEFAULT 0,
  next_sync_at TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT '',
  last_status TEXT NOT NULL DEFAULT '',
  last_synced_at TEXT NOT NULL DEFAULT '',
  lease_owner TEXT NOT NULL DEFAULT '',
  lease_until TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY(workspace,id),
  UNIQUE(workspace,name)
);
CREATE INDEX IF NOT EXISTS idx_fidelity_sources_ready ON fidelity_replication_sources(enabled,mode,next_sync_at,lease_until);
CREATE TABLE IF NOT EXISTS fidelity_replication_runs (
  id ` + store.AutoID() + `,
  workspace TEXT NOT NULL,
  source_id TEXT NOT NULL,
  status TEXT NOT NULL,
  discovered INTEGER NOT NULL DEFAULT 0,
  imported INTEGER NOT NULL DEFAULT 0,
  updated INTEGER NOT NULL DEFAULT 0,
  skipped INTEGER NOT NULL DEFAULT 0,
  conflicted INTEGER NOT NULL DEFAULT 0,
  registry_only INTEGER NOT NULL DEFAULT 0,
  pruned INTEGER NOT NULL DEFAULT 0,
  errors INTEGER NOT NULL DEFAULT 0,
  error_items TEXT NOT NULL DEFAULT '[]',
  started_by TEXT NOT NULL DEFAULT '',
  started_at TEXT NOT NULL,
  completed_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_fidelity_replication_runs_source ON fidelity_replication_runs(workspace,source_id,id);
CREATE TABLE IF NOT EXISTS fidelity_replica_resources (
  workspace TEXT NOT NULL,
  source_id TEXT NOT NULL,
  external_id TEXT NOT NULL,
  resource_id TEXT NOT NULL,
  fingerprint TEXT NOT NULL,
  last_seen_at TEXT NOT NULL,
  PRIMARY KEY(workspace,source_id,external_id),
  UNIQUE(workspace,resource_id)
);
CREATE INDEX IF NOT EXISTS idx_fidelity_replica_resources_source ON fidelity_replica_resources(workspace,source_id,last_seen_at);
`}, {Name: "fidelity/003_reviewed_fixtures", SQL: `
CREATE TABLE IF NOT EXISTS fidelity_fixtures (
  workspace TEXT NOT NULL,
  id TEXT NOT NULL,
  name TEXT NOT NULL,
  run_id TEXT NOT NULL,
  capture_id TEXT NOT NULL,
  format TEXT NOT NULL,
  interaction_count INTEGER NOT NULL,
  reviewed_by TEXT NOT NULL,
  document TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY(workspace,id),
  UNIQUE(workspace,name),
  UNIQUE(workspace,run_id)
);
CREATE INDEX IF NOT EXISTS idx_fidelity_fixtures_created ON fidelity_fixtures(workspace,created_at,id);
`}}
}
