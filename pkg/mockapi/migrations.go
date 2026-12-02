// Package mockapi serves deterministic responses compiled from OpenAPI 3.x.
package mockapi

import "github.com/nimbus-all-cloud/emulator/pkg/db"

func Migrations() []db.Migration {
	return []db.Migration{{Name: "extensibility/002_openapi_mocks", SQL: `
CREATE TABLE IF NOT EXISTS ext_mock_specs (
  workspace TEXT NOT NULL,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  openapi_version TEXT NOT NULL,
  document TEXT NOT NULL,
  operations TEXT NOT NULL,
  operation_count INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY(workspace,name)
);
CREATE INDEX IF NOT EXISTS idx_ext_mock_specs_updated
  ON ext_mock_specs(workspace,updated_at,name);
`}}
}
