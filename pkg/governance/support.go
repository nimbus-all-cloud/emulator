package governance

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	buildversion "github.com/nimbus-all-cloud/emulator/pkg/version"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type supportAudit struct {
	ID        int64  `json:"id"`
	Timestamp string `json:"timestamp"`
	Provider  string `json:"provider"`
	Service   string `json:"service"`
	Action    string `json:"action"`
	Principal string `json:"principal"`
	Status    int    `json:"status"`
}

// SupportBundle builds a redacted tar.gz diagnostic archive. It deliberately
// excludes request bodies, token/session material, SIEM credentials, identity
// provider secrets, environment values, and emulated resource attributes.
func (e *Engine) SupportBundle(ctx context.Context) ([]byte, error) {
	workspace := workspacectx.From(ctx)
	now := time.Now().UTC()
	files := map[string]any{}
	files["manifest.json"] = map[string]any{
		"format": "nimbus-support-v1", "generated_at": now.Format(time.RFC3339Nano),
		"version": buildversion.Current, "workspace": workspace, "redacted": true,
	}
	files["runtime.json"] = map[string]any{
		"database_dialect": e.store.Dialect(), "auth_configured": envPresent("NIMBUS_AUTH"),
		"database_url_configured": envPresent("DATABASE_URL"), "license_configured": envPresent("NIMBUS_LICENSE_FILE"),
		"oidc_configured": envPresent("NIMBUS_OIDC_ISSUER"), "saml_configured": envPresent("NIMBUS_SAML_METADATA_URL") || envPresent("NIMBUS_SAML_METADATA_FILE"),
	}
	quota, err := e.GetQuota(workspace)
	if err != nil {
		return nil, err
	}
	files["governance/quota.json"] = quota
	status, err := e.quotaStatus(ctx)
	if err != nil {
		return nil, err
	}
	files["governance/status.json"] = status
	locks, err := e.ListLocks(ctx)
	if err != nil {
		return nil, err
	}
	files["governance/locks.json"] = locks
	sinks, err := e.ListSIEMSinks(ctx)
	if err != nil {
		return nil, err
	}
	files["governance/siem-sinks-redacted.json"] = sinks
	runs, err := e.ListRetentionRuns(ctx, 25)
	if err != nil {
		return nil, err
	}
	files["governance/retention-runs.json"] = runs
	usage, err := e.Usage(ctx, now.AddDate(0, 0, -29).Format("2006-01-02"), now.Format("2006-01-02"), false)
	if err != nil {
		return nil, err
	}
	files["governance/usage-30d.json"] = usage

	resources, err := e.store.ListResourcesContext(ctx, "", "")
	if err != nil {
		return nil, err
	}
	resourceCounts := map[string]int{}
	for _, resource := range resources {
		resourceCounts[resource.Provider+"/"+resource.Service]++
	}
	files["resource-counts.json"] = resourceCounts

	migrations, err := appliedMigrationRows(ctx, e.store)
	if err != nil {
		return nil, err
	}
	files["migrations.json"] = migrations
	audits, err := e.store.ListAuditContext(ctx, 100, 0)
	if err != nil {
		return nil, err
	}
	redacted := make([]supportAudit, 0, len(audits))
	for _, entry := range audits {
		redacted = append(redacted, supportAudit{ID: entry.ID, Timestamp: entry.Ts, Provider: entry.Provider,
			Service: entry.Service, Action: entry.Action, Principal: entry.Principal, Status: entry.Status})
	}
	files["recent-audit-redacted.json"] = redacted

	var buffer bytes.Buffer
	gzipWriter, err := gzip.NewWriterLevel(&buffer, gzip.BestSpeed)
	if err != nil {
		return nil, err
	}
	tarWriter := tar.NewWriter(gzipWriter)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		body, err := json.MarshalIndent(files[name], "", "  ")
		if err != nil {
			tarWriter.Close()
			gzipWriter.Close()
			return nil, fmt.Errorf("encode support file %s: %w", name, err)
		}
		body = append(body, '\n')
		header := &tar.Header{Name: name, Mode: 0o600, Size: int64(len(body)), ModTime: now}
		if err := tarWriter.WriteHeader(header); err != nil {
			return nil, err
		}
		if _, err := tarWriter.Write(body); err != nil {
			return nil, err
		}
	}
	if err := tarWriter.Close(); err != nil {
		return nil, err
	}
	if err := gzipWriter.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func envPresent(key string) bool { return os.Getenv(key) != "" }

type migrationRow struct {
	Name      string `json:"name"`
	AppliedAt string `json:"applied_at"`
}

func appliedMigrationRows(ctx context.Context, store *db.Store) ([]migrationRow, error) {
	rows, err := store.DB().QueryContext(ctx, `SELECT name,applied_at FROM schema_migrations ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []migrationRow{}
	for rows.Next() {
		var row migrationRow
		if err := rows.Scan(&row.Name, &row.AppliedAt); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}
