package adminapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// ServiceCatalog is the static list of emulatable services per provider
// (SPEC §8.3). Order is stable and defines the response order of
// GET /api/v1/services.
var ServiceCatalog = map[string][]string{
	"aws":   {"s3", "sqs", "sns", "dynamodb", "lambda", "iam", "sts", "ec2", "ecs", "eks", "rds", "secretsmanager", "logs", "wafv2", "ecr", "kms", "ssm", "events", "kinesis", "cloudwatch", "stepfunctions", "apigateway", "apigatewayv2", "elbv2", "route53", "cloudfront", "acm", "autoscaling", "cloudformation", "dynamodbstreams", "firehose", "ses", "sesv2", "kafka", "glue", "athena", "ebs", "efs", "emr", "elasticache", "opensearch", "cognito", "appsync", "cloudmap", "appconfig", "backup", "cloudtrail", "config", "resourcegroups", "cloudcontrol", "inspector2", "organizations", "account", "bedrock", "iot", "scheduler", "transfer", "batch", "dsql", "rdsdata", "s3tables", "s3files", "waf"},
	"azure": {"blob", "resourcegroups", "keyvault", "vnet", "acr", "functions", "aks"},
	"gcp":   {"storage", "pubsub", "firestore", "secretmanager", "run", "sql", "gke"},
}

// serviceCountAliases maps a catalog provider/service to additional registry
// service names whose resource rows count toward it. Needed where a provider
// package registers resources under a service string that differs from the
// catalog name (e.g. Azure network → "network", container registry →
// "containerregistry").
var serviceCountAliases = map[string][]string{
	"azure/vnet": {"network"},
	"azure/acr":  {"containerregistry"},
}

// ServiceInfo is one row of GET /api/v1/services.
type ServiceInfo struct {
	Provider      string `json:"provider"`
	Name          string `json:"name"`
	Enabled       bool   `json:"enabled"`
	ResourceCount int    `json:"resource_count"`
}

// catalogKnown reports whether provider/service is in the static catalog.
func catalogKnown(provider, service string) bool {
	for _, s := range ServiceCatalog[provider] {
		if s == service {
			return true
		}
	}
	return false
}

func runtimeCatalog(configured map[string][]string) map[string][]string {
	if len(configured) == 0 {
		return ServiceCatalog
	}
	return configured
}

func runtimeCatalogKnown(catalog map[string][]string, provider, service string) bool {
	for _, candidate := range runtimeCatalog(catalog)[provider] {
		if candidate == service {
			return true
		}
	}
	return false
}

// serviceEnabled reads the enabled flag from service_config; default true
// when no row exists.
func serviceEnabled(st *db.Store, workspace, provider, service string) (bool, error) {
	var enabled int
	err := st.DB().QueryRow(st.Rebind(
		`SELECT enabled FROM service_config WHERE workspace = ? AND provider = ? AND service = ?`),
		workspace, provider, service).Scan(&enabled)
	if err == sql.ErrNoRows {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return enabled != 0, nil
}

// IsEnabled reports whether an emulation service is enabled in
// service_config (SPEC §8.3). Unknown or unconfigured services default to
// enabled; a nil store or a query error also yields true (fail-open so a
// dashboard misconfiguration cannot brick the gateway). The gateway/main
// agent wires this into provider request dispatch: when IsEnabled returns
// false the service should respond 403 {"error":"service disabled"}.
func IsEnabled(st *db.Store, provider, service string) bool {
	return IsEnabledContext(context.Background(), st, provider, service)
}

func IsEnabledContext(ctx context.Context, st *db.Store, provider, service string) bool {
	if st == nil {
		return true
	}
	enabled, err := serviceEnabled(st, workspacectx.From(ctx), provider, service)
	if err != nil {
		return true
	}
	return enabled
}

// EnableAllServicesFromEnv reports whether the process should force-enable
// every catalog service at startup. Controlled by NIMBUS_ENABLE_ALL_SERVICES;
// any value other than 0/false/no/off enables the behavior. Default is true
// so a fresh container or compose stack always starts with the full catalog
// available.
func EnableAllServicesFromEnv() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("NIMBUS_ENABLE_ALL_SERVICES")))
	switch v {
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

// EnsureAllServicesEnabled upserts every service in ServiceCatalog into
// service_config with enabled = 1. It runs at startup when
// NIMBUS_ENABLE_ALL_SERVICES is on, guaranteeing that all emulated services
// are reachable on a fresh database and that any services disabled via the
// dashboard are re-enabled on restart.
func EnsureAllServicesEnabled(st *db.Store) error {
	return EnsureServicesEnabled(st, ServiceCatalog)
}

// EnsureServicesEnabled enables an exact runtime catalog, including loaded
// plugin services, without mutating the package-level built-in catalog.
func EnsureServicesEnabled(st *db.Store, catalog map[string][]string) error {
	if st == nil {
		return nil
	}
	tx, err := st.DB().Begin()
	if err != nil {
		return err
	}
	stmt := st.Rebind(
		`INSERT INTO service_config(workspace, provider, service, enabled) VALUES ('default', ?, ?, 1)
		 ON CONFLICT(workspace, provider, service) DO UPDATE SET enabled = 1`)
	for provider, services := range runtimeCatalog(catalog) {
		for _, service := range services {
			if _, err := tx.Exec(stmt, provider, service); err != nil {
				tx.Rollback()
				return err
			}
		}
	}
	return tx.Commit()
}

// countResourcesByService returns resource counts keyed by
// "provider/service".
func countResourcesByService(ctx context.Context, st *db.Store) (map[string]int, error) {
	rows, err := st.DB().Query(st.Rebind(`SELECT provider, service, COUNT(*) FROM resources WHERE workspace = ? GROUP BY provider, service`), workspacectx.From(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var p, s string
		var n int
		if err := rows.Scan(&p, &s, &n); err != nil {
			return nil, err
		}
		out[p+"/"+s] = n
	}
	return out, rows.Err()
}

// handleServices serves GET /services: static catalog joined with
// service_config and resources counts.
func (d Deps) handleServices(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	counts, err := countResourcesByService(r.Context(), d.Store)
	if err != nil {
		d.logErr("count resources by service", err)
		writeError(w, http.StatusInternalServerError, "count resources failed")
		return
	}
	catalog := runtimeCatalog(d.ServiceCatalog)
	providers := make([]string, 0, len(catalog))
	for p := range catalog {
		providers = append(providers, p)
	}
	sort.Strings(providers)

	out := []ServiceInfo{}
	for _, provider := range providers {
		for _, name := range catalog[provider] {
			enabled, err := serviceEnabled(d.Store, workspacectx.From(r.Context()), provider, name)
			if err != nil {
				d.logErr("read service_config", err)
				writeError(w, http.StatusInternalServerError, "read service config failed")
				return
			}
			n := counts[provider+"/"+name]
			for _, alias := range serviceCountAliases[provider+"/"+name] {
				n += counts[provider+"/"+alias]
			}
			out = append(out, ServiceInfo{
				Provider: provider, Name: name, Enabled: enabled, ResourceCount: n,
			})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"services": out})
}

// parseToggleBody reads an optional JSON body for the toggle endpoint.
// Returns (pin, havePin, err): havePin is true when the body explicitly set
// "enabled". Empty bodies are valid (pure flip semantics).
func parseToggleBody(r *http.Request) (pin bool, havePin bool, err error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
	if err != nil {
		return false, false, err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return false, false, nil
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return false, false, err
	}
	raw, ok := payload["enabled"]
	if !ok {
		return false, false, nil
	}
	if err := json.Unmarshal(raw, &pin); err != nil {
		return false, false, errors.New(`"enabled" must be a boolean`)
	}
	return pin, true, nil
}

// handleToggleService serves POST /services/{provider}/{service}/toggle:
// flip the enabled flag in service_config and return the new state.
func (d Deps) handleToggleService(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	provider, service := r.PathValue("provider"), r.PathValue("service")
	if !runtimeCatalogKnown(d.ServiceCatalog, provider, service) {
		writeError(w, http.StatusNotFound, "unknown service")
		return
	}
	// Body handling: empty body = flip. A non-empty body must be valid JSON
	// and may pin the desired state via {"enabled": true|false}; anything
	// else is rejected with 400 and never mutates state.
	pin, havePin, bodyErr := parseToggleBody(r)
	if bodyErr != nil {
		writeError(w, http.StatusBadRequest, "invalid request body: "+bodyErr.Error())
		return
	}
	workspace := workspacectx.From(r.Context())
	enabled, err := serviceEnabled(d.Store, workspace, provider, service)
	if err != nil {
		d.logErr("read service_config", err)
		writeError(w, http.StatusInternalServerError, "read service config failed")
		return
	}
	newEnabled := 0
	if !enabled {
		newEnabled = 1
	}
	if havePin {
		if pin {
			newEnabled = 1
		} else {
			newEnabled = 0
		}
	}
	// ON CONFLICT upsert syntax is shared by SQLite and Postgres.
	_, err = d.Store.DB().Exec(d.Store.Rebind(
		`INSERT INTO service_config(workspace, provider, service, enabled) VALUES (?, ?, ?, ?)
		 ON CONFLICT(workspace, provider, service) DO UPDATE SET enabled = excluded.enabled`),
		workspace, provider, service, newEnabled)
	if err != nil {
		d.logErr("toggle service", err)
		writeError(w, http.StatusInternalServerError, "toggle failed")
		return
	}
	counts, _ := countResourcesByService(r.Context(), d.Store)
	n := counts[provider+"/"+service]
	for _, alias := range serviceCountAliases[provider+"/"+service] {
		n += counts[provider+"/"+alias]
	}
	writeJSON(w, http.StatusOK, ServiceInfo{
		Provider: provider, Name: service, Enabled: newEnabled == 1, ResourceCount: n,
	})
}
