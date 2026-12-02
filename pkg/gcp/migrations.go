package gcp

import (
	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

// Migration DDL owned by each GCP service (SPEC §4.2). Names follow the
// gcp/<service>/NNN_<name> convention. All statements run on both SQLite
// and Postgres; binary blob columns switch BLOB/BYTEA and auto-increment
// keys switch per dialect via db.Store helpers (SPEC §2).
//
// Primary-table convention (contract addendum A): each service's
// first-listed table carries name/region/attributes/created_at/updated_at
// so externally inserted minimal rows (terraform import) list correctly.

const primaryCols = `
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL`

func blobType(st *db.Store) string {
	if st != nil && st.Dialect() == db.DialectPostgres {
		return "BYTEA"
	}
	return "BLOB"
}

func autoID(st *db.Store) string {
	if st != nil {
		return st.AutoID()
	}
	return "INTEGER PRIMARY KEY AUTOINCREMENT"
}

func storageMigrations(st *db.Store) []db.Migration {
	return []db.Migration{{
		Name: "gcp/storage/001_init",
		SQL: `CREATE TABLE IF NOT EXISTS gcp_gcs_buckets (` + primaryCols + `,
	PRIMARY KEY (workspace, name));
CREATE TABLE IF NOT EXISTS gcp_gcs_objects (
	workspace TEXT NOT NULL DEFAULT 'default',
	bucket TEXT NOT NULL,
	name TEXT NOT NULL,
	content_type TEXT NOT NULL DEFAULT 'application/octet-stream',
	size INTEGER NOT NULL DEFAULT 0,
	md5 TEXT NOT NULL DEFAULT '',
	content ` + blobType(st) + `,
	metadata TEXT NOT NULL DEFAULT '{}',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (workspace, bucket, name)
)`,
	}}
}

func pubsubMigrations(st *db.Store) []db.Migration {
	return []db.Migration{{
		Name: "gcp/pubsub/001_init",
		SQL: `CREATE TABLE IF NOT EXISTS gcp_pubsub_topics (` + primaryCols + `,
	PRIMARY KEY (workspace, name));
CREATE TABLE IF NOT EXISTS gcp_pubsub_subscriptions (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	topic TEXT NOT NULL DEFAULT '',
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS gcp_pubsub_messages (
	workspace TEXT NOT NULL DEFAULT 'default',
	id ` + autoID(st) + `,
	topic TEXT NOT NULL,
	subscription TEXT NOT NULL DEFAULT '',
	data ` + blobType(st) + `,
	msg_attributes TEXT NOT NULL DEFAULT '{}',
	publish_time TEXT NOT NULL,
	deadline TEXT NOT NULL DEFAULT '',
	delivery_attempt INTEGER NOT NULL DEFAULT 0
)`,
	}}
}

func firestoreMigrations(st *db.Store) []db.Migration {
	return []db.Migration{{
		Name: "gcp/firestore/001_init",
		SQL: `CREATE TABLE IF NOT EXISTS gcp_firestore_documents (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	project TEXT NOT NULL DEFAULT '',
	database TEXT NOT NULL DEFAULT '(default)',
	parent TEXT NOT NULL DEFAULT '',
	collection TEXT NOT NULL DEFAULT '',
	doc_id TEXT NOT NULL DEFAULT '',
	fields TEXT NOT NULL DEFAULT '{}',
	PRIMARY KEY (workspace, name)
)`,
	}}
}

func secretManagerMigrations(st *db.Store) []db.Migration {
	return []db.Migration{{
		Name: "gcp/secretmanager/001_init",
		SQL: `CREATE TABLE IF NOT EXISTS gcp_secrets (` + primaryCols + `,
	PRIMARY KEY (workspace, name));
CREATE TABLE IF NOT EXISTS gcp_secret_versions (
	workspace TEXT NOT NULL DEFAULT 'default',
	secret TEXT NOT NULL,
	version TEXT NOT NULL,
	data ` + blobType(st) + `,
	state TEXT NOT NULL DEFAULT 'ENABLED',
	created_at TEXT NOT NULL,
	PRIMARY KEY (workspace, secret, version)
)`,
	}}
}

func runMigrations(st *db.Store) []db.Migration {
	return []db.Migration{{
		Name: "gcp/run/001_init",
		SQL: `CREATE TABLE IF NOT EXISTS gcp_run_services (` + primaryCols + `,
	project TEXT NOT NULL DEFAULT '',
	location TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (workspace, name))`,
	}}
}

func sqlMigrations(st *db.Store) []db.Migration {
	return []db.Migration{{
		Name: "gcp/sql/001_init",
		SQL: `CREATE TABLE IF NOT EXISTS gcp_sql_instances (` + primaryCols + `,
	project TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (workspace, name))`,
	}}
}

func gkeMigrations(st *db.Store) []db.Migration {
	return []db.Migration{{
		Name: "gcp/gke/001_init",
		SQL: `CREATE TABLE IF NOT EXISTS gcp_gke_clusters (` + primaryCols + `,
	project TEXT NOT NULL DEFAULT '',
	location TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (workspace, name))`,
	}}
}
