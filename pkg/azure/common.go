// Package azure implements the Azure service emulation of SPEC §6.
//
// Endpoint style: ARM control plane
// (/subscriptions/{sub}/resourceGroups/{rg}/providers/... with api-version)
// for management operations; the Blob service uses the storage data plane
// (/{container}/{blob} with x-ms-* headers, restype/comp query params).
// Errors are ARM OData JSON (control plane) or Azure Storage XML (data plane).
// Credentials, SAS tokens and connection strings are accepted and never
// validated (SPEC §3.4).
package azure

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/admissionctx"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// DefaultSubscriptionID is used when a caller omits the subscription segment
// (SPEC §6).
const DefaultSubscriptionID = "00000000-0000-0000-0000-000000000000"

// defaultLocation is applied when a request body carries no location.
const defaultLocation = "eastus"

func compensateRejectedResource(ctx context.Context, st *db.Store, table, name string, logger *slog.Logger) {
	if admissionctx.Err(ctx) == nil {
		return
	}
	if _, err := st.DB().ExecContext(ctx, st.Rebind(`DELETE FROM `+table+` WHERE workspace=? AND name=?`), workspacectx.From(ctx), name); err != nil {
		logger.Warn("azure: compensate quota-rejected resource", "table", table, "name", name, "err", err)
	}
}

// base carries the shared dependencies for every Azure service.
type base struct {
	deps gateway.Deps
}

func (base) Provider() string { return "azure" }

func (b base) store() *db.Store  { return b.deps.Store }
func (b base) log() *slog.Logger { return b.deps.LoggerOrDefault() }
func (b base) now(ctx context.Context) string {
	return b.store().Now(ctx).Format(time.RFC3339Nano)
}

// DeleteServiceResource implements gateway.ServiceResourceDeleter for Azure
// resources that use the shared primary-table conventions. AKS and Functions
// override this fallback to remove their Docker children first.
func (b base) DeleteServiceResource(ctx context.Context, service, typ, name string) error {
	workspace := workspacectx.From(ctx)
	exec := func(query string, args ...any) error {
		_, err := b.store().DB().ExecContext(ctx, b.store().Rebind(query), args...)
		return err
	}
	switch service + "/" + typ {
	case "blob/container":
		if err := exec(`DELETE FROM azure_blob_blocks WHERE workspace=? AND container=?`, workspace, name); err != nil {
			return err
		}
		if err := exec(`DELETE FROM azure_blobs WHERE workspace=? AND container=?`, workspace, name); err != nil {
			return err
		}
		return exec(`DELETE FROM azure_blob_containers WHERE workspace=? AND name=?`, workspace, name)
	case "resourcegroups/resource_group":
		return exec(`DELETE FROM azure_resource_groups WHERE workspace=? AND name=?`, workspace, name)
	case "keyvault/vault":
		if err := exec(`DELETE FROM azure_kv_secrets WHERE workspace=? AND vault=?`, workspace, name); err != nil {
			return err
		}
		if err := exec(`DELETE FROM azure_kv_keys WHERE workspace=? AND vault=?`, workspace, name); err != nil {
			return err
		}
		return exec(`DELETE FROM azure_keyvaults WHERE workspace=? AND name=?`, workspace, name)
	case "network/vnet":
		return exec(`DELETE FROM azure_vnets WHERE workspace=? AND name=?`, workspace, name)
	case "network/nsg":
		return exec(`DELETE FROM azure_nsgs WHERE workspace=? AND name=?`, workspace, name)
	case "containerregistry/registry":
		return exec(`DELETE FROM azure_registries WHERE workspace=? AND name=?`, workspace, name)
	default:
		return nil
	}
}
func nowUTC() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// uuid returns a random RFC 4122 v4 UUID string.
func uuid() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	s := hex.EncodeToString(b[:])
	return s[0:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:32]
}

// shortID returns 16 lowercase hex chars (Key Vault version ids, dns hashes).
func shortID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// newETag returns an Azure-style quoted ETag.
func newETag() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return `"0x` + strings.ToUpper(hex.EncodeToString(b[:])) + `"`
}

// writeJSON emits an ARM-style JSON response.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

// writeARMError emits an ARM OData error body (SPEC §6).
func writeARMError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{"code": code, "message": message},
	})
}

// readJSONBody tolerantly decodes a JSON object body; empty bodies decode to
// an empty map. Non-object JSON or malformed input is an error.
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

// str extracts a string field from a decoded JSON map.
func str(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

// strOr returns the string field or a fallback when absent/empty.
func strOr(m map[string]any, key, fallback string) string {
	if v := str(m, key); v != "" {
		return v
	}
	return fallback
}

// obj extracts (or creates) a nested object field.
func obj(m map[string]any, key string) map[string]any {
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	return map[string]any{}
}

// locationOf resolves the Azure location for a create request body.
func locationOf(body map[string]any) string {
	return strOr(body, "location", defaultLocation)
}

// armID builds a canonical ARM resource id.
func armID(sub, rg, providerNS, typePath, name string) string {
	if sub == "" {
		sub = DefaultSubscriptionID
	}
	return fmt.Sprintf("/subscriptions/%s/resourceGroups/%s/providers/%s/%s/%s",
		sub, rg, providerNS, typePath, name)
}

// normalizeSub returns the path subscription or the default when empty.
func normalizeSub(sub string) string {
	if sub == "" {
		return DefaultSubscriptionID
	}
	return sub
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

// canonicalize overlays row-level columns onto a stored attributes document
// so minimal rows inserted externally (terraform import: name + region only)
// still serialize as well-formed ARM resources on list/get (addendum A).
func canonicalize(attrs map[string]any, name, region, resourceGroup, typ string) map[string]any {
	out := map[string]any{}
	for k, v := range attrs {
		out[k] = v
	}
	if _, ok := out["name"]; !ok {
		out["name"] = name
	}
	if typ != "" {
		if _, ok := out["type"]; !ok {
			out["type"] = typ
		}
	}
	if _, ok := out["location"]; !ok && region != "" {
		out["location"] = region
	}
	props := obj(out, "properties")
	if _, ok := props["provisioningState"]; !ok {
		props["provisioningState"] = "Succeeded"
	}
	out["properties"] = props
	return out
}

// ensureResourceGroup implements emulator leniency (SPEC §6): control-plane
// PUTs referencing a nonexistent resource group auto-create it and log.
func ensureResourceGroup(ctx context.Context, d gateway.Deps, sub, rg, location string) {
	if rg == "" {
		return
	}
	st := d.Store
	var count int
	if err := st.DB().QueryRow(st.Rebind(
		`SELECT COUNT(1) FROM azure_resource_groups WHERE workspace = ? AND name = ?`), workspacectx.From(ctx), rg).Scan(&count); err != nil {
		d.LoggerOrDefault().Warn("azure: resource group probe failed", "rg", rg, "err", err)
		return
	}
	if count > 0 {
		return
	}
	if location == "" {
		location = defaultLocation
	}
	now := st.Now(ctx).Format(time.RFC3339Nano)
	attrs := map[string]any{
		"id":       fmt.Sprintf("/subscriptions/%s/resourceGroups/%s", normalizeSub(sub), rg),
		"name":     rg,
		"type":     "Microsoft.Resources/resourceGroups",
		"location": location,
		"properties": map[string]any{
			"provisioningState": "Succeeded",
		},
		"tags": map[string]any{},
	}
	if _, err := st.DB().Exec(st.Rebind(
		`INSERT INTO azure_resource_groups(workspace, name, region, attributes, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)`), workspacectx.From(ctx), rg, location, mustJSON(attrs), now, now); err != nil {
		d.LoggerOrDefault().Warn("azure: auto-create resource group failed", "rg", rg, "err", err)
		return
	}
	if err := st.RegisterResourceContext(ctx, db.Resource{
		Provider: "azure", Service: "resourcegroups", Type: "resource_group",
		Name: rg, Region: location, Attributes: mustJSON(attrs),
	}); err != nil {
		compensateRejectedResource(ctx, st, "azure_resource_groups", rg, d.LoggerOrDefault())
		d.LoggerOrDefault().Warn("azure: register auto-created resource group failed", "rg", rg, "err", err)
	}
	d.LoggerOrDefault().Info("azure: auto-created missing resource group (emulator leniency)",
		"resource_group", rg, "subscription", normalizeSub(sub))
}

// scanAttrsRow is a small helper for scanning (name, region, attributes)
// triples from primary-convention tables.
type attrsRow struct {
	name   string
	region string
	rg     string
	attrs  string
}

// queryAttrsRows runs a SELECT name, region, resource_group?, attributes
// style query. cols controls the exact column list; every column must scan
// into the returned struct in order.
func queryAttrsRows(ctx context.Context, st *db.Store, query string, args ...any) ([]attrsRow, error) {
	rows, err := st.DB().Query(st.Rebind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []attrsRow
	for rows.Next() {
		var r attrsRow
		if err := rows.Scan(&r.name, &r.region, &r.rg, &r.attrs); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// getAttrsRow loads one primary-convention row, or sql.ErrNoRows.
func getAttrsRow(ctx context.Context, st *db.Store, query string, args ...any) (attrsRow, error) {
	var r attrsRow
	err := st.DB().QueryRow(st.Rebind(query), args...).Scan(&r.name, &r.region, &r.rg, &r.attrs)
	if err != nil {
		return attrsRow{}, err
	}
	return r, nil
}

// isNotFound reports whether err is an empty-row result.
func isNotFound(err error) bool { return err == sql.ErrNoRows }

// resourceFor builds a registry entry for an Azure resource.
func resourceFor(service, typ, name, region, attrsJSON string) db.Resource {
	return db.Resource{
		Provider: "azure", Service: service, Type: typ,
		Name: name, Region: region, Attributes: attrsJSON,
	}
}
