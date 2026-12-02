package workspaces

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

var providerStateTables = []string{
	"aws_cw_log_events", "aws_cw_log_groups", "aws_cw_log_streams",
	"aws_dynamodb_items", "aws_dynamodb_tables", "aws_ec2_instances",
	"aws_ec2_security_groups", "aws_ec2_subnets", "aws_ec2_vpcs",
	"aws_iam_roles", "aws_iam_users", "aws_lambda_functions",
	"aws_lambda_invocations", "aws_rds_instances", "aws_s3_buckets",
	"aws_s3_objects", "aws_s3_parts", "aws_s3_uploads",
	"aws_secret_versions", "aws_secrets", "aws_sns_subscriptions",
	"aws_sns_topics", "aws_sqs_messages", "aws_sqs_queues",
	"aws_ecr_repositories", "aws_ecr_images", "aws_kms_keys",
	"aws_kms_aliases", "aws_ssm_parameters", "aws_eventbridge_rules",
	"aws_eventbridge_targets", "aws_eventbridge_events",
	"aws_kinesis_streams", "aws_kinesis_records", "aws_cloudwatch_metrics",
	"aws_sfn_state_machines", "aws_sfn_executions",
	"azure_aks_clusters", "azure_blob_blocks", "azure_blob_containers",
	"azure_blobs", "azure_function_apps", "azure_keyvaults", "azure_kv_keys",
	"azure_kv_secrets", "azure_nsgs", "azure_registries",
	"azure_resource_groups", "azure_vnets", "gcp_firestore_documents",
	"gcp_gcs_buckets", "gcp_gcs_objects", "gcp_gke_clusters",
	"gcp_pubsub_messages", "gcp_pubsub_subscriptions", "gcp_pubsub_topics",
	"gcp_run_services", "gcp_secret_versions", "gcp_secrets", "gcp_sql_instances",
}

func scopeProviderTables(st *db.Store, tx *sql.Tx) error {
	if st.Dialect() == db.DialectPostgres {
		if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(564922042)`); err != nil {
			return err
		}
		for _, table := range providerStateTables {
			if err := scopePostgresTable(st, tx, table); err != nil {
				return fmt.Errorf("scope %s: %w", table, err)
			}
		}
		return nil
	}
	for _, table := range providerStateTables {
		if err := scopeSQLiteTable(tx, table); err != nil {
			return fmt.Errorf("scope %s: %w", table, err)
		}
	}
	return nil
}

type sqliteColumn struct {
	Name       string
	Type       string
	NotNull    bool
	DefaultSQL sql.NullString
	PKOrder    int
}

func scopeSQLiteTable(tx *sql.Tx, table string) error {
	columns, originalSQL, indexes, err := sqliteTableDefinition(tx, table)
	if err != nil {
		return err
	}
	if len(columns) == 0 { // defensive: an optional table was not registered
		return nil
	}
	for _, column := range columns {
		if column.Name == "workspace" {
			return nil
		}
	}
	pk := append([]sqliteColumn(nil), columns...)
	sort.Slice(pk, func(i, j int) bool {
		if pk[i].PKOrder == 0 {
			return false
		}
		if pk[j].PKOrder == 0 {
			return true
		}
		return pk[i].PKOrder < pk[j].PKOrder
	})
	var primary []string
	for _, column := range pk {
		if column.PKOrder > 0 {
			primary = append(primary, quote(column.Name))
		}
	}
	autoPrimary := len(primary) == 1 && strings.Contains(strings.ToUpper(originalSQL), "AUTOINCREMENT")

	defs := []string{`"workspace" TEXT NOT NULL DEFAULT 'default'`}
	names := make([]string, 0, len(columns))
	for _, column := range columns {
		definition := quote(column.Name)
		if column.Type != "" {
			definition += " " + column.Type
		}
		if autoPrimary && column.PKOrder > 0 {
			definition += " PRIMARY KEY AUTOINCREMENT"
		} else {
			if column.NotNull {
				definition += " NOT NULL"
			}
			if column.DefaultSQL.Valid {
				definition += " DEFAULT " + column.DefaultSQL.String
			}
		}
		defs = append(defs, definition)
		names = append(names, quote(column.Name))
	}
	if len(primary) > 0 && !autoPrimary {
		defs = append(defs, "PRIMARY KEY (\"workspace\", "+strings.Join(primary, ", ")+")")
	}
	temporary := table + "_pre_workspace"
	statements := []string{
		`ALTER TABLE ` + quote(table) + ` RENAME TO ` + quote(temporary),
		`CREATE TABLE ` + quote(table) + ` (` + strings.Join(defs, ", ") + `)`,
		`INSERT INTO ` + quote(table) + ` ("workspace", ` + strings.Join(names, ", ") + `) SELECT 'default', ` + strings.Join(names, ", ") + ` FROM ` + quote(temporary),
		`DROP TABLE ` + quote(temporary),
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil {
			return err
		}
	}
	for _, indexSQL := range indexes {
		if _, err := tx.Exec(indexSQL); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`CREATE INDEX IF NOT EXISTS ` + quote("idx_"+table+"_workspace") + ` ON ` + quote(table) + `("workspace")`)
	return err
}

func sqliteTableDefinition(tx *sql.Tx, table string) ([]sqliteColumn, string, []string, error) {
	rows, err := tx.Query(`PRAGMA table_info(` + quote(table) + `)`)
	if err != nil {
		return nil, "", nil, err
	}
	var columns []sqliteColumn
	for rows.Next() {
		var cid int
		var column sqliteColumn
		var notNull int
		if err := rows.Scan(&cid, &column.Name, &column.Type, &notNull, &column.DefaultSQL, &column.PKOrder); err != nil {
			rows.Close()
			return nil, "", nil, err
		}
		column.NotNull = notNull != 0
		columns = append(columns, column)
	}
	rows.Close()
	var original string
	_ = tx.QueryRow(`SELECT COALESCE(sql,'') FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&original)
	indexRows, err := tx.Query(`SELECT sql FROM sqlite_master WHERE type='index' AND tbl_name=? AND sql IS NOT NULL ORDER BY name`, table)
	if err != nil {
		return nil, "", nil, err
	}
	var indexes []string
	for indexRows.Next() {
		var statement string
		if err := indexRows.Scan(&statement); err != nil {
			indexRows.Close()
			return nil, "", nil, err
		}
		indexes = append(indexes, statement)
	}
	indexRows.Close()
	return columns, original, indexes, nil
}

func scopePostgresTable(st *db.Store, tx *sql.Tx, table string) error {
	var exists int
	if err := tx.QueryRow(st.Rebind(`SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='public' AND table_name=?`), table).Scan(&exists); err != nil || exists == 0 {
		return err
	}
	var scoped int
	if err := tx.QueryRow(st.Rebind(`SELECT COUNT(*) FROM information_schema.columns WHERE table_schema='public' AND table_name=? AND column_name='workspace'`), table).Scan(&scoped); err != nil {
		return err
	}
	if scoped > 0 {
		return nil
	}
	if _, err := tx.Exec(`ALTER TABLE ` + quote(table) + ` ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default'`); err != nil {
		return err
	}
	rows, err := tx.Query(st.Rebind(`SELECT a.attname, format_type(a.atttypid,a.atttypmod)
		FROM pg_index i JOIN pg_attribute a ON a.attrelid=i.indrelid AND a.attnum=ANY(i.indkey)
		WHERE i.indrelid=?::regclass AND i.indisprimary ORDER BY array_position(i.indkey,a.attnum)`), table)
	if err != nil {
		return err
	}
	var primary []string
	var types []string
	for rows.Next() {
		var name, typ string
		if err := rows.Scan(&name, &typ); err != nil {
			rows.Close()
			return err
		}
		primary = append(primary, quote(name))
		types = append(types, strings.ToLower(typ))
	}
	rows.Close()
	serialLike := len(primary) == 1 && (strings.Contains(types[0], "integer") || strings.Contains(types[0], "bigint"))
	if len(primary) > 0 && !serialLike {
		var constraint string
		if err := tx.QueryRow(st.Rebind(`SELECT constraint_name FROM information_schema.table_constraints WHERE table_schema='public' AND table_name=? AND constraint_type='PRIMARY KEY'`), table).Scan(&constraint); err != nil {
			return err
		}
		if _, err := tx.Exec(`ALTER TABLE ` + quote(table) + ` DROP CONSTRAINT ` + quote(constraint)); err != nil {
			return err
		}
		if _, err := tx.Exec(`ALTER TABLE ` + quote(table) + ` ADD PRIMARY KEY("workspace", ` + strings.Join(primary, ", ") + `)`); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`CREATE INDEX IF NOT EXISTS ` + quote("idx_"+table+"_workspace") + ` ON ` + quote(table) + `("workspace")`)
	return err
}

func quote(identifier string) string { return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"` }
