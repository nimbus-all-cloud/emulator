// Package events implements the durable Nimbus event and webhook outbox.
package events

import "github.com/nimbus-all-cloud/emulator/pkg/db"

// Migrations returns SQLite/PostgreSQL-compatible event state.
func Migrations() []db.Migration {
	return []db.Migration{{Name: "extensibility/001_events_webhooks", SQL: `
CREATE TABLE IF NOT EXISTS ext_events (
  workspace TEXT NOT NULL,
  id TEXT NOT NULL,
  type TEXT NOT NULL,
  provider TEXT NOT NULL DEFAULT '',
  service TEXT NOT NULL DEFAULT '',
  method TEXT NOT NULL DEFAULT '',
  path TEXT NOT NULL DEFAULT '',
  status INTEGER NOT NULL DEFAULT 0,
  data TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL,
  PRIMARY KEY(workspace,id)
);
CREATE INDEX IF NOT EXISTS idx_ext_events_created ON ext_events(workspace,created_at,id);
CREATE TABLE IF NOT EXISTS ext_webhooks (
  workspace TEXT NOT NULL,
  id TEXT NOT NULL,
  name TEXT NOT NULL,
  url TEXT NOT NULL,
  secret_env TEXT NOT NULL DEFAULT '',
  event_types TEXT NOT NULL DEFAULT '["*"]',
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY(workspace,id),
  UNIQUE(workspace,name)
);
CREATE TABLE IF NOT EXISTS ext_webhook_deliveries (
  workspace TEXT NOT NULL,
  id TEXT NOT NULL,
  event_id TEXT NOT NULL,
  webhook_id TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending',
  attempts INTEGER NOT NULL DEFAULT 0,
  next_attempt_at TEXT NOT NULL,
  lease_until TEXT NOT NULL DEFAULT '',
  response_status INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  delivered_at TEXT NOT NULL DEFAULT '',
  PRIMARY KEY(workspace,id)
);
CREATE INDEX IF NOT EXISTS idx_ext_deliveries_ready
  ON ext_webhook_deliveries(status,next_attempt_at,lease_until);
CREATE INDEX IF NOT EXISTS idx_ext_deliveries_event
  ON ext_webhook_deliveries(workspace,event_id,created_at);
`}}
}
