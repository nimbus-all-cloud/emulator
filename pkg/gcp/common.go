// Package gcp implements the 7 GCP service emulations of SPEC §7:
// Cloud Storage (JSON REST + object media/multipart upload + signed-URL
// acceptance), Pub/Sub (REST and gRPC via genproto pubsubv1 types),
// Firestore (REST v1 documents + runQuery), Secret Manager, Cloud Run (v2),
// Cloud SQL (v1beta4, Docker postgres with simulated fallback) and GKE
// (k3s via Docker with simulated fallback).
//
// Endpoint style: Google REST JSON (/{v1,v2}/... with a {project} path
// parameter, default project nimbus-project). Errors are google.rpc.Status
// JSON: {"error":{"code":int,"message":...,"status":"NOT_FOUND"}}.
// Credentials (OAuth tokens, service-account JSON) are accepted and never
// validated (SPEC §3.4).
//
// Every service writes its primary table per contract addendum A
// (name/region/attributes/created_at/updated_at) so minimal rows inserted
// externally (terraform import) list correctly, and calls
// RegisterResource/DeregisterResource on every create/delete.
package gcp

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/admissionctx"
	"github.com/nimbus-all-cloud/emulator/pkg/cloudctx"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// DefaultProject is used when a request omits or wildcards the project
// segment (SPEC §7).
const DefaultProject = "nimbus-project"

// base carries the shared dependencies for every GCP service.
type base struct {
	deps gateway.Deps
}

func (base) Provider() string { return "gcp" }

func (b base) store() *db.Store  { return b.deps.Store }
func (b base) log() *slog.Logger { return b.deps.LoggerOrDefault() }

func (b base) now(ctx context.Context) string {
	return b.store().Now(ctx).Format(time.RFC3339Nano)
}

// DeleteServiceResource implements gateway.ServiceResourceDeleter for GCP
// primary-table resources. Cloud SQL and GKE override it for Docker teardown.
func (b base) DeleteServiceResource(ctx context.Context, service, typ, name string) error {
	workspace := workspacectx.From(ctx)
	exec := func(query string, args ...any) error {
		_, err := b.store().DB().ExecContext(ctx, b.store().Rebind(query), args...)
		return err
	}
	switch service + "/" + typ {
	case "storage/bucket":
		if err := exec(`DELETE FROM gcp_gcs_objects WHERE workspace=? AND bucket=?`, workspace, name); err != nil {
			return err
		}
		return exec(`DELETE FROM gcp_gcs_buckets WHERE workspace=? AND name=?`, workspace, name)
	case "pubsub/subscription":
		if err := exec(`DELETE FROM gcp_pubsub_messages WHERE workspace=? AND subscription=?`, workspace, name); err != nil {
			return err
		}
		return exec(`DELETE FROM gcp_pubsub_subscriptions WHERE workspace=? AND name=?`, workspace, name)
	case "pubsub/topic":
		rows, err := b.store().DB().QueryContext(ctx, b.store().Rebind(
			`SELECT name FROM gcp_pubsub_subscriptions WHERE workspace=? AND topic=?`), workspace, name)
		if err != nil {
			return err
		}
		var subscriptions []string
		for rows.Next() {
			var subscription string
			if err := rows.Scan(&subscription); err != nil {
				rows.Close()
				return err
			}
			subscriptions = append(subscriptions, subscription)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, subscription := range subscriptions {
			if err := b.DeleteServiceResource(ctx, "pubsub", "subscription", subscription); err != nil {
				return err
			}
			b.deregister(ctx, "pubsub", "subscription", subscription)
			_ = b.store().RemoveLinksForContext(ctx, db.ResourceID("gcp", "pubsub", "subscription", subscription))
		}
		if err := exec(`DELETE FROM gcp_pubsub_messages WHERE workspace=? AND topic=?`, workspace, name); err != nil {
			return err
		}
		return exec(`DELETE FROM gcp_pubsub_topics WHERE workspace=? AND name=?`, workspace, name)
	case "firestore/collection":
		parts := strings.SplitN(name, "/", 3)
		if len(parts) != 3 {
			return fmt.Errorf("invalid Firestore collection registry name %q", name)
		}
		parent, collection := "", parts[2]
		if i := strings.LastIndexByte(parts[2], '/'); i >= 0 {
			parent, collection = parts[2][:i], parts[2][i+1:]
		}
		return exec(`DELETE FROM gcp_firestore_documents WHERE workspace=? AND project=? AND database=? AND parent=? AND collection=?`,
			workspace, parts[0], parts[1], parent, collection)
	case "secretmanager/secret":
		if err := exec(`DELETE FROM gcp_secret_versions WHERE workspace=? AND secret=?`, workspace, name); err != nil {
			return err
		}
		return exec(`DELETE FROM gcp_secrets WHERE workspace=? AND name=?`, workspace, name)
	case "run/run_service":
		return exec(`DELETE FROM gcp_run_services WHERE workspace=? AND name=?`, workspace, name)
	default:
		return nil
	}
}

// uuid returns a random RFC 4122 v4 UUID string.
func uuid() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	s := hex.EncodeToString(b[:])
	return s[0:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:32]
}

// shortID returns 16 lowercase hex chars (versions, generations, hashes).
func shortID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func md5b64(b []byte) string {
	sum := md5.Sum(b)
	return base64.StdEncoding.EncodeToString(sum[:])
}

// --- Google JSON responses ---

// writeJSON emits a Google-style JSON response.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

// statusError writes a google.rpc.Status JSON error body (SPEC §7).
func statusError(w http.ResponseWriter, httpStatus int, grpcStatus, msg string) {
	writeJSON(w, httpStatus, map[string]any{
		"error": map[string]any{
			"code":    httpStatus,
			"message": msg,
			"status":  grpcStatus,
		},
	})
}

func notFound(w http.ResponseWriter, msg string) { statusError(w, 404, "NOT_FOUND", msg) }
func badRequest(w http.ResponseWriter, msg string) {
	statusError(w, 400, "INVALID_ARGUMENT", msg)
}
func alreadyExists(w http.ResponseWriter, msg string) {
	statusError(w, 409, "ALREADY_EXISTS", msg)
}
func internalErr(w http.ResponseWriter, msg string) { statusError(w, 500, "INTERNAL", msg) }

// --- decoded-body field helpers ---

// readJSONBody tolerantly decodes a JSON object body; an empty body decodes
// to an empty map.
func readJSONBody(r *http.Request) (map[string]any, error) {
	out := map[string]any{}
	if r.Body == nil {
		return out, nil
	}
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&out); err != nil {
		if err.Error() == "EOF" {
			return out, nil
		}
		return nil, err
	}
	return out, nil
}

func str(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func strOr(m map[string]any, key, fallback string) string {
	if v := str(m, key); v != "" {
		return v
	}
	return fallback
}

func obj(m map[string]any, key string) map[string]any {
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	return map[string]any{}
}

// normalizeProject maps empty/"-" project segments to the default project.
func normalizeProject(p string) string {
	if p == "" || p == "-" {
		return DefaultProject
	}
	return p
}

// mustJSON marshals v, falling back to "{}" on error (attributes columns).
func mustJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// decodeAttrs parses an attributes column into a map (tolerant).
func decodeAttrs(raw string) map[string]any {
	out := map[string]any{}
	if raw == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

// --- generic resource registry write-through (SPEC §4.3 contract) ---

func (b base) register(ctx context.Context, service, typ, name, region string, attrs any) {
	region = cloudctx.Region(ctx, region)
	if err := b.store().RegisterResourceContext(ctx, db.Resource{
		Provider:   "gcp",
		Service:    service,
		Type:       typ,
		Name:       name,
		Region:     region,
		Attributes: mustJSON(attrs),
	}); err != nil {
		if admissionctx.Err(ctx) != nil {
			b.rollbackRejectedResource(ctx, service, typ, name)
		}
		b.log().Warn("gcp: register resource failed",
			"service", service, "type", typ, "name", name, "err", err)
	}
}

func (b base) rollbackRejectedResource(ctx context.Context, service, typ, name string) {
	table := ""
	switch service + "/" + typ {
	case "storage/bucket":
		table = "gcp_gcs_buckets"
	case "pubsub/topic":
		table = "gcp_pubsub_topics"
	case "pubsub/subscription":
		table = "gcp_pubsub_subscriptions"
	case "secretmanager/secret":
		table = "gcp_secrets"
	case "run/run_service":
		table = "gcp_run_services"
	case "sql/sql_instance":
		table = "gcp_sql_instances"
	case "gke/gke_cluster":
		table = "gcp_gke_clusters"
	}
	if table == "" {
		return
	}
	workspace := workspacectx.From(ctx)
	if service == "secretmanager" {
		_, _ = b.store().DB().ExecContext(ctx, b.store().Rebind(`DELETE FROM gcp_secret_versions WHERE workspace=? AND secret=?`), workspace, name)
	}
	if _, err := b.store().DB().ExecContext(ctx, b.store().Rebind(`DELETE FROM `+table+` WHERE workspace=? AND name=?`), workspace, name); err != nil {
		b.log().Warn("gcp: compensate quota-rejected resource", "service", service, "type", typ, "name", name, "err", err)
	}
}

func (b base) deregister(ctx context.Context, service, typ, name string) {
	if err := b.store().DeregisterResourceContext(ctx, "gcp", service, typ, name); err != nil {
		b.log().Warn("gcp: deregister resource failed",
			"service", service, "type", typ, "name", name, "err", err)
	}
}

// --- primary-table helpers (contract addendum A) ---

// putPrimary upserts a primary-table row (name, region, attributes,
// created_at, updated_at) plus optional extra columns.
func (b base) putPrimary(ctx context.Context, table, name, region, attributes string, extraCols []string, extraVals []any) error {
	region = cloudctx.Region(ctx, region)
	cols := "(workspace, name, region, attributes, created_at, updated_at"
	vals := "(?, ?, ?, ?, ?, ?"
	timestamp := b.now(ctx)
	args := []any{workspacectx.From(ctx), name, region, attributes, timestamp, timestamp}
	for i, c := range extraCols {
		cols += ", " + c
		vals += ", ?"
		args = append(args, extraVals[i])
	}
	cols += ")"
	vals += ")"
	q := fmt.Sprintf(`INSERT INTO %s %s VALUES %s
		ON CONFLICT(workspace, name) DO UPDATE SET region=excluded.region,
		attributes=excluded.attributes, updated_at=excluded.updated_at`, table, cols, vals)
	for _, c := range extraCols {
		q += ", " + c + "=excluded." + c
	}
	_, err := b.store().DB().Exec(b.store().Rebind(q), args...)
	return err
}

// primaryRow is one row of a primary table scanned for list/get ops.
type primaryRow struct {
	Name       string
	Region     string
	Attributes string
	CreatedAt  string
	UpdatedAt  string
}

// listPrimary scans a primary table so externally imported rows appear in
// list responses (contract addendum A). Extra columns are appended to the
// SELECT when non-empty (they must be TEXT-ish and are discarded).
func (b base) listPrimary(ctx context.Context, table, where string, args ...any) ([]primaryRow, error) {
	q := fmt.Sprintf(`SELECT name, region, attributes, COALESCE(created_at,''), COALESCE(updated_at,'') FROM %s`, table)
	args = append([]any{workspacectx.From(ctx)}, args...)
	q += ` WHERE workspace = ?`
	if where != "" {
		q += ` AND (` + where + `)`
	}
	q += ` ORDER BY name`
	rows, err := b.store().DB().Query(b.store().Rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []primaryRow
	for rows.Next() {
		var r primaryRow
		if err := rows.Scan(&r.Name, &r.Region, &r.Attributes, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// getPrimary fetches one primary-table row, or nil when absent.
func (b base) getPrimary(ctx context.Context, table, name string) (*primaryRow, error) {
	rows, err := b.listPrimary(ctx, table, `name = ?`, name)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

func (b base) deletePrimary(ctx context.Context, table, name string) error {
	_, err := b.store().DB().Exec(b.store().Rebind(
		fmt.Sprintf(`DELETE FROM %s WHERE workspace = ? AND name = ?`, table)), workspacectx.From(ctx), name)
	return err
}
