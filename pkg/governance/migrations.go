// Package governance implements Nimbus 1.0 workspace quotas, usage
// metering/chargeback, advisory resource locks, compliance retention, SIEM
// webhook delivery, and support diagnostics.
package governance

import "github.com/nimbus-all-cloud/emulator/pkg/db"

// Migrations returns additive, dual-dialect governance state. All operational
// timestamps use wall time; deterministic cloud clocks never affect quotas,
// lock expiry, retention, or delivery retries.
func Migrations(store *db.Store) []db.Migration {
	return []db.Migration{{
		Name: "governance/001_controls",
		SQL: `
CREATE TABLE IF NOT EXISTS governance_quotas (
  workspace TEXT PRIMARY KEY,
  max_resources INTEGER NOT NULL DEFAULT 0,
  max_requests_per_minute INTEGER NOT NULL DEFAULT 0,
  max_monthly_cost REAL NOT NULL DEFAULT 0,
  max_storage_bytes BIGINT NOT NULL DEFAULT 0,
  audit_retention_days INTEGER NOT NULL DEFAULT 0,
  request_retention_days INTEGER NOT NULL DEFAULT 0,
  updated_by TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS governance_locks (
  workspace TEXT NOT NULL,
  id TEXT NOT NULL,
  provider TEXT NOT NULL DEFAULT '',
  service TEXT NOT NULL DEFAULT '',
  path_pattern TEXT NOT NULL DEFAULT '',
  resource_id TEXT NOT NULL DEFAULT '',
  owner TEXT NOT NULL,
  reason TEXT NOT NULL DEFAULT '',
  expires_at TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY(workspace,id)
);
CREATE INDEX IF NOT EXISTS idx_governance_locks_match ON governance_locks(workspace,provider,service);
CREATE INDEX IF NOT EXISTS idx_governance_locks_expiry ON governance_locks(expires_at);
CREATE TABLE IF NOT EXISTS governance_usage_daily (
  workspace TEXT NOT NULL,
  day TEXT NOT NULL,
  provider TEXT NOT NULL,
  service TEXT NOT NULL,
  requests BIGINT NOT NULL DEFAULT 0,
  mutations BIGINT NOT NULL DEFAULT 0,
  errors BIGINT NOT NULL DEFAULT 0,
  request_bytes BIGINT NOT NULL DEFAULT 0,
  response_bytes BIGINT NOT NULL DEFAULT 0,
  latency_ms BIGINT NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL,
  PRIMARY KEY(workspace,day,provider,service)
);
CREATE INDEX IF NOT EXISTS idx_governance_usage_day ON governance_usage_daily(day,workspace);
CREATE TABLE IF NOT EXISTS governance_rate_windows (
  workspace TEXT NOT NULL,
  window_start TEXT NOT NULL,
  requests BIGINT NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL,
  PRIMARY KEY(workspace,window_start)
);
CREATE INDEX IF NOT EXISTS idx_governance_rate_updated ON governance_rate_windows(updated_at);
CREATE TABLE IF NOT EXISTS governance_resource_events (
  id ` + store.AutoID() + `,
  workspace TEXT NOT NULL,
  resource_id TEXT NOT NULL,
  action TEXT NOT NULL,
  provider TEXT NOT NULL,
  service TEXT NOT NULL,
  monthly_cost REAL NOT NULL DEFAULT 0,
  storage_bytes BIGINT NOT NULL DEFAULT 0,
  at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_governance_resource_events_ws_at ON governance_resource_events(workspace,at,id);
CREATE INDEX IF NOT EXISTS idx_governance_resource_events_id ON governance_resource_events(workspace,resource_id,id);
CREATE TABLE IF NOT EXISTS governance_siem_sinks (
  id TEXT PRIMARY KEY,
  workspace TEXT NOT NULL,
  name TEXT NOT NULL,
  url TEXT NOT NULL,
  format TEXT NOT NULL DEFAULT 'json',
  secret TEXT NOT NULL DEFAULT '',
  authorization_header TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL DEFAULT 1,
  batch_size INTEGER NOT NULL DEFAULT 100,
  cursor_id BIGINT NOT NULL DEFAULT 0,
  attempts INTEGER NOT NULL DEFAULT 0,
  next_attempt_at TEXT NOT NULL DEFAULT '',
  last_error TEXT NOT NULL DEFAULT '',
  lease_owner TEXT NOT NULL DEFAULT '',
  lease_until TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE(workspace,name)
);
CREATE INDEX IF NOT EXISTS idx_governance_siem_ready ON governance_siem_sinks(enabled,next_attempt_at);
CREATE TABLE IF NOT EXISTS governance_siem_deliveries (
  id ` + store.AutoID() + `,
  sink_id TEXT NOT NULL,
  workspace TEXT NOT NULL,
  first_audit_id BIGINT NOT NULL DEFAULT 0,
  last_audit_id BIGINT NOT NULL DEFAULT 0,
  event_count INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL,
  http_status INTEGER NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  attempted_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_governance_siem_deliveries_sink ON governance_siem_deliveries(sink_id,id);
CREATE TABLE IF NOT EXISTS governance_retention_runs (
  id ` + store.AutoID() + `,
  workspace TEXT NOT NULL,
  audit_deleted BIGINT NOT NULL DEFAULT 0,
  requests_deleted BIGINT NOT NULL DEFAULT 0,
  run_by TEXT NOT NULL DEFAULT '',
  started_at TEXT NOT NULL,
  completed_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_governance_retention_runs_ws ON governance_retention_runs(workspace,id);
`,
	}, {
		Name: "governance/002_resource_event_backfill",
		SQL: `
INSERT INTO governance_resource_events
  (workspace,resource_id,action,provider,service,monthly_cost,storage_bytes,at)
SELECT r.workspace,r.id,'create',r.provider,r.service,r.cost_monthly,
       LENGTH(r.id)+LENGTH(r.name)+LENGTH(r.attributes),r.created_at
FROM resources r
WHERE NOT EXISTS (
  SELECT 1 FROM governance_resource_events e
  WHERE e.workspace=r.workspace AND e.resource_id=r.id
);
`,
	}}
}
