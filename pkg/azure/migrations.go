package azure

import (
	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

// Migration DDL owned by each Azure service (SPEC §4.2). Names follow the
// azure/<service>/NNN_<name> convention. All statements run on both SQLite
// and Postgres; binary blob columns switch BLOB/BYTEA per dialect (SPEC §2).

// Primary-table convention (contract addendum A): each service's first-listed
// table carries name/region/attributes/created_at/updated_at so externally
// inserted minimal rows (terraform import) list correctly.

const blobContainersDDL = `CREATE TABLE IF NOT EXISTS azure_blob_containers (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (workspace, name)
)`

func blobMigrations(st *db.Store) []db.Migration {
	bin := "BLOB"
	if st != nil && st.Dialect() == db.DialectPostgres {
		bin = "BYTEA"
	}
	return []db.Migration{{
		Name: "azure/blob/001_init",
		SQL: blobContainersDDL + `;
CREATE TABLE IF NOT EXISTS azure_blobs (
	workspace TEXT NOT NULL DEFAULT 'default',
	container TEXT NOT NULL,
	name TEXT NOT NULL,
	content_type TEXT NOT NULL DEFAULT 'application/octet-stream',
	content ` + bin + `,
	metadata TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (workspace, container, name)
);
CREATE TABLE IF NOT EXISTS azure_blob_blocks (
	workspace TEXT NOT NULL DEFAULT 'default',
	container TEXT NOT NULL,
	blob TEXT NOT NULL,
	block_id TEXT NOT NULL,
	content ` + bin + `,
	created_at TEXT NOT NULL,
	PRIMARY KEY (workspace, container, blob, block_id)
)`,
	}}
}

func resourceGroupMigrations() []db.Migration {
	return []db.Migration{{
		Name: "azure/resourcegroups/001_init",
		SQL: `CREATE TABLE IF NOT EXISTS azure_resource_groups (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (workspace, name)
)`,
	}}
}

func keyVaultMigrations() []db.Migration {
	return []db.Migration{{
		Name: "azure/keyvault/001_init",
		SQL: `CREATE TABLE IF NOT EXISTS azure_keyvaults (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	resource_group TEXT NOT NULL DEFAULT '',
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS azure_kv_secrets (
	workspace TEXT NOT NULL DEFAULT 'default',
	vault TEXT NOT NULL,
	name TEXT NOT NULL,
	version TEXT NOT NULL,
	value TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (workspace, vault, name, version)
);
CREATE TABLE IF NOT EXISTS azure_kv_keys (
	workspace TEXT NOT NULL DEFAULT 'default',
	vault TEXT NOT NULL,
	name TEXT NOT NULL,
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (workspace, vault, name)
)`,
	}}
}

func networkMigrations() []db.Migration {
	return []db.Migration{{
		Name: "azure/network/001_init",
		SQL: `CREATE TABLE IF NOT EXISTS azure_vnets (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	resource_group TEXT NOT NULL DEFAULT '',
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS azure_nsgs (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	resource_group TEXT NOT NULL DEFAULT '',
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (workspace, name)
)`,
	}}
}

func acrMigrations() []db.Migration {
	return []db.Migration{{
		Name: "azure/containerregistry/001_init",
		SQL: `CREATE TABLE IF NOT EXISTS azure_registries (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	resource_group TEXT NOT NULL DEFAULT '',
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (workspace, name)
)`,
	}}
}

func functionsMigrations() []db.Migration {
	return []db.Migration{{
		Name: "azure/functions/001_init",
		SQL: `CREATE TABLE IF NOT EXISTS azure_function_apps (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	resource_group TEXT NOT NULL DEFAULT '',
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (workspace, name)
)`,
	}}
}

func aksMigrations() []db.Migration {
	return []db.Migration{{
		Name: "azure/aks/001_init",
		SQL: `CREATE TABLE IF NOT EXISTS azure_aks_clusters (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	resource_group TEXT NOT NULL DEFAULT '',
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (workspace, name)
)`,
	}}
}
