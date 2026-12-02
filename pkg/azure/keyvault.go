package azure

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// keyVaultService implements SPEC §6 Key Vault: ARM control plane for vaults
// plus a path-style data plane for secrets (with versions) and keys
// (metadata only). Data-plane paths are /vaults/{vault}/secrets|keys/... —
// reachable via the /azure/ prefix or the azure.localhost host.
type keyVaultService struct {
	base
}

func (s *keyVaultService) Name() string { return "keyvault" }

func (s *keyVaultService) Migrations() []db.Migration { return keyVaultMigrations() }

func (s *keyVaultService) RegisterHTTP(mux *http.ServeMux) {
	for _, seg := range []string{"resourceGroups", "resourcegroups"} {
		pfx := fmt.Sprintf("/subscriptions/{sub}/%s/{rg}/providers/Microsoft.KeyVault/vaults", seg)
		mux.HandleFunc("PUT "+pfx+"/{vault}", s.putVault)
		mux.HandleFunc("GET "+pfx+"/{vault}", s.getVault)
		mux.HandleFunc("DELETE "+pfx+"/{vault}", s.deleteVault)
		mux.HandleFunc("GET "+pfx, s.listVaultsRG)
	}
	mux.HandleFunc("GET /subscriptions/{sub}/providers/Microsoft.KeyVault/vaults", s.listVaultsSub)

	// Data plane (path style).
	mux.HandleFunc("PUT /vaults/{vault}/secrets/{name}", s.setSecret)
	mux.HandleFunc("GET /vaults/{vault}/secrets/{name}", s.getSecret)
	mux.HandleFunc("DELETE /vaults/{vault}/secrets/{name}", s.deleteSecret)
	mux.HandleFunc("GET /vaults/{vault}/secrets/{name}/versions", s.listSecretVersions)
	mux.HandleFunc("GET /vaults/{vault}/secrets/{name}/{version}", s.getSecretVersion)
	mux.HandleFunc("GET /vaults/{vault}/secrets", s.listSecrets)
	mux.HandleFunc("POST /vaults/{vault}/keys/{name}/create", s.createKey)
	mux.HandleFunc("PUT /vaults/{vault}/keys/{name}", s.createKey)
	mux.HandleFunc("GET /vaults/{vault}/keys/{name}", s.getKey)
	mux.HandleFunc("DELETE /vaults/{vault}/keys/{name}", s.deleteKey)
	mux.HandleFunc("GET /vaults/{vault}/keys", s.listKeys)
}

// ---- vaults (ARM control plane) ----

func (s *keyVaultService) putVault(w http.ResponseWriter, r *http.Request) {
	sub := normalizeSub(r.PathValue("sub"))
	rg := r.PathValue("rg")
	name := r.PathValue("vault")
	body, err := readJSONBody(r)
	if err != nil {
		writeARMError(w, http.StatusBadRequest, "InvalidRequestContent", err.Error())
		return
	}
	location := locationOf(body)
	ensureResourceGroup(r.Context(), s.deps, sub, rg, location)

	st := s.store()
	created := s.now(r.Context())
	exists := false
	if row, err := getAttrsRow(r.Context(), st,
		`SELECT name, region, resource_group, attributes FROM azure_keyvaults WHERE workspace = ? AND name = ?`,
		workspacectx.From(r.Context()), name); err == nil {
		exists = true
		created = strOr(decodeAttrs(row.attrs), "createdAt", created)
	}

	props := obj(body, "properties")
	if str(props, "tenantId") == "" {
		props["tenantId"] = DefaultSubscriptionID
	}
	if _, ok := props["sku"]; !ok {
		props["sku"] = map[string]any{"family": "A", "name": "standard"}
	}
	if _, ok := props["accessPolicies"]; !ok {
		props["accessPolicies"] = []any{}
	}
	props["vaultUri"] = "https://" + name + ".vault.azure.net/"
	props["provisioningState"] = "Succeeded"

	attrs := map[string]any{
		"id":         armID(sub, rg, "Microsoft.KeyVault", "vaults", name),
		"name":       name,
		"type":       "Microsoft.KeyVault/vaults",
		"location":   location,
		"tags":       obj(body, "tags"),
		"properties": props,
		"createdAt":  created,
	}
	attrsJSON := mustJSON(attrs)
	now := s.now(r.Context())
	if _, err := st.DB().Exec(st.Rebind(
		`INSERT INTO azure_keyvaults(workspace, name, resource_group, region, attributes, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(workspace, name) DO UPDATE SET resource_group=excluded.resource_group,
			region=excluded.region, attributes=excluded.attributes, updated_at=excluded.updated_at`),
		workspacectx.From(r.Context()), name, rg, location, attrsJSON, created, now); err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	if err := st.RegisterResourceContext(r.Context(), db.Resource{
		Provider: "azure", Service: "keyvault", Type: "vault",
		Name: name, Region: location, Attributes: attrsJSON,
	}); err != nil {
		compensateRejectedResource(r.Context(), st, "azure_keyvaults", name, s.log())
		s.log().Warn("azure: register vault failed", "vault", name, "err", err)
	}
	status := http.StatusCreated
	if exists {
		status = http.StatusOK
	}
	writeJSON(w, status, attrs)
}

func (s *keyVaultService) getVault(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("vault")
	row, err := getAttrsRow(r.Context(), s.store(),
		`SELECT name, region, resource_group, attributes FROM azure_keyvaults WHERE workspace = ? AND name = ?`,
		workspacectx.From(r.Context()), name)
	if err != nil {
		writeARMError(w, http.StatusNotFound, "VaultNotFound",
			fmt.Sprintf("Vault '%s' could not be found.", name))
		return
	}
	writeJSON(w, http.StatusOK, canonicalize(decodeAttrs(row.attrs), row.name, row.region, row.rg, "Microsoft.KeyVault/vaults"))
}

func (s *keyVaultService) deleteVault(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("vault")
	st := s.store()
	workspace := workspacectx.From(r.Context())
	res, err := st.DB().Exec(st.Rebind(`DELETE FROM azure_keyvaults WHERE workspace = ? AND name = ?`), workspace, name)
	if err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeARMError(w, http.StatusNotFound, "VaultNotFound",
			fmt.Sprintf("Vault '%s' could not be found.", name))
		return
	}
	_, _ = st.DB().Exec(st.Rebind(`DELETE FROM azure_kv_secrets WHERE workspace = ? AND vault = ?`), workspace, name)
	_, _ = st.DB().Exec(st.Rebind(`DELETE FROM azure_kv_keys WHERE workspace = ? AND vault = ?`), workspace, name)
	if err := st.DeregisterResourceContext(r.Context(), "azure", "keyvault", "vault", name); err != nil {
		s.log().Warn("azure: deregister vault failed", "vault", name, "err", err)
	}
	w.WriteHeader(http.StatusOK)
}

func (s *keyVaultService) listVaultsRG(w http.ResponseWriter, r *http.Request) {
	s.listVaults(r.Context(), w, `SELECT name, region, resource_group, attributes FROM azure_keyvaults WHERE workspace = ? AND resource_group = ? ORDER BY name`,
		workspacectx.From(r.Context()), r.PathValue("rg"))
}

func (s *keyVaultService) listVaultsSub(w http.ResponseWriter, r *http.Request) {
	s.listVaults(r.Context(), w, `SELECT name, region, resource_group, attributes FROM azure_keyvaults WHERE workspace = ? ORDER BY name`,
		workspacectx.From(r.Context()))
}

func (s *keyVaultService) listVaults(ctx context.Context, w http.ResponseWriter, query string, args ...any) {
	rows, err := queryAttrsRows(ctx, s.store(), query, args...)
	if err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	value := make([]any, 0, len(rows))
	for _, row := range rows {
		value = append(value, canonicalize(decodeAttrs(row.attrs), row.name, row.region, row.rg, "Microsoft.KeyVault/vaults"))
	}
	writeJSON(w, http.StatusOK, map[string]any{"value": value})
}

// vaultURI resolves the data-plane base URI for a vault.
func (s *keyVaultService) vaultURI(ctx context.Context, name string) string {
	row, err := getAttrsRow(ctx, s.store(),
		`SELECT name, region, resource_group, attributes FROM azure_keyvaults WHERE workspace = ? AND name = ?`,
		workspacectx.From(ctx), name)
	if err == nil {
		if uri := str(obj(decodeAttrs(row.attrs), "properties"), "vaultUri"); uri != "" {
			return strings.TrimSuffix(uri, "/") + "/"
		}
	}
	return "https://" + name + ".vault.azure.net/"
}

// ensureVault auto-creates a vault on data-plane writes (emulator leniency).
func (s *keyVaultService) ensureVault(ctx context.Context, name string) {
	st := s.store()
	var count int
	if err := st.DB().QueryRow(st.Rebind(
		`SELECT COUNT(1) FROM azure_keyvaults WHERE workspace = ? AND name = ?`),
		workspacectx.From(ctx), name).Scan(&count); err != nil || count > 0 {
		return
	}
	s.log().Info("azure: auto-created missing key vault (emulator leniency)", "vault", name)
	now := s.now(ctx)
	attrs := map[string]any{
		"name":     name,
		"type":     "Microsoft.KeyVault/vaults",
		"location": defaultLocation,
		"properties": map[string]any{
			"tenantId":          DefaultSubscriptionID,
			"vaultUri":          "https://" + name + ".vault.azure.net/",
			"provisioningState": "Succeeded",
			"sku":               map[string]any{"family": "A", "name": "standard"},
		},
		"createdAt": now,
	}
	attrsJSON := mustJSON(attrs)
	if _, err := st.DB().Exec(st.Rebind(
		`INSERT INTO azure_keyvaults(workspace, name, resource_group, region, attributes, created_at, updated_at)
		 VALUES (?, ?, '', ?, ?, ?, ?)`), workspacectx.From(ctx), name, defaultLocation, attrsJSON, now, now); err != nil {
		s.log().Warn("azure: auto-create vault failed", "vault", name, "err", err)
		return
	}
	if err := st.RegisterResourceContext(ctx, db.Resource{
		Provider: "azure", Service: "keyvault", Type: "vault",
		Name: name, Region: defaultLocation, Attributes: attrsJSON,
	}); err != nil {
		compensateRejectedResource(ctx, st, "azure_keyvaults", name, s.log())
	}
}

// ---- secrets (data plane) ----

func secretDoc(vaultURI, name, version, value, contentType string, tags map[string]any, created, updated int64, enabled bool) map[string]any {
	doc := map[string]any{
		"value": value,
		"id":    vaultURI + "secrets/" + name + "/" + version,
		"attributes": map[string]any{
			"enabled":       enabled,
			"created":       created,
			"updated":       updated,
			"recoveryLevel": "Recoverable+Purgeable",
		},
	}
	if contentType != "" {
		doc["contentType"] = contentType
	}
	if len(tags) > 0 {
		doc["tags"] = tags
	}
	return doc
}

func (s *keyVaultService) setSecret(w http.ResponseWriter, r *http.Request) {
	vault, name := r.PathValue("vault"), r.PathValue("name")
	body, err := readJSONBody(r)
	if err != nil {
		writeARMError(w, http.StatusBadRequest, "BadParameter", err.Error())
		return
	}
	s.ensureVault(r.Context(), vault)
	st := s.store()
	version := shortID()
	now := s.now(r.Context())
	unix := s.store().Now(r.Context()).Unix()
	attrs := map[string]any{
		"contentType": str(body, "contentType"),
		"tags":        obj(body, "tags"),
		"enabled":     true,
		"created":     unix,
		"updated":     unix,
	}
	if a := obj(body, "attributes"); a != nil {
		if e, ok := a["enabled"].(bool); ok {
			attrs["enabled"] = e
		}
	}
	if _, err := st.DB().Exec(st.Rebind(
		`INSERT INTO azure_kv_secrets(workspace, vault, name, version, value, attributes, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`),
		workspacectx.From(r.Context()), vault, name, version, str(body, "value"), mustJSON(attrs), now, now); err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, secretDoc(s.vaultURI(r.Context(), vault), name, version,
		str(body, "value"), str(body, "contentType"), obj(body, "tags"), unix, unix,
		attrs["enabled"].(bool)))
}

// kvSecretRow is one row of azure_kv_secrets.
type kvSecretRow struct {
	version string
	value   string
	attrs   string
}

func (s *keyVaultService) latestSecret(ctx context.Context, vault, name string) (*kvSecretRow, error) {
	row := s.store().DB().QueryRow(s.store().Rebind(
		`SELECT version, value, attributes FROM azure_kv_secrets
		 WHERE workspace = ? AND vault = ? AND name = ? ORDER BY created_at DESC, updated_at DESC LIMIT 1`),
		workspacectx.From(ctx), vault, name)
	var out kvSecretRow
	if err := row.Scan(&out.version, &out.value, &out.attrs); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *keyVaultService) getSecret(w http.ResponseWriter, r *http.Request) {
	vault, name := r.PathValue("vault"), r.PathValue("name")
	secret, err := s.latestSecret(r.Context(), vault, name)
	if err != nil {
		writeARMError(w, http.StatusNotFound, "SecretNotFound",
			fmt.Sprintf("A secret with (name/id) %s was not found in this key vault.", name))
		return
	}
	s.writeSecret(r.Context(), w, vault, name, secret)
}

func (s *keyVaultService) getSecretVersion(w http.ResponseWriter, r *http.Request) {
	vault, name, version := r.PathValue("vault"), r.PathValue("name"), r.PathValue("version")
	row := s.store().DB().QueryRow(s.store().Rebind(
		`SELECT version, value, attributes FROM azure_kv_secrets WHERE workspace = ? AND vault = ? AND name = ? AND version = ?`),
		workspacectx.From(r.Context()), vault, name, version)
	var secret kvSecretRow
	if err := row.Scan(&secret.version, &secret.value, &secret.attrs); err != nil {
		writeARMError(w, http.StatusNotFound, "SecretNotFound",
			fmt.Sprintf("A secret with (name/id) %s/%s was not found in this key vault.", name, version))
		return
	}
	s.writeSecret(r.Context(), w, vault, name, &secret)
}

func (s *keyVaultService) writeSecret(ctx context.Context, w http.ResponseWriter, vault, name string, secret *kvSecretRow) {
	attrs := decodeAttrs(secret.attrs)
	enabled, _ := attrs["enabled"].(bool)
	created, _ := attrs["created"].(float64)
	updated, _ := attrs["updated"].(float64)
	writeJSON(w, http.StatusOK, secretDoc(s.vaultURI(ctx, vault), name, secret.version,
		secret.value, str(attrs, "contentType"), obj(attrs, "tags"),
		int64(created), int64(updated), enabled))
}

func (s *keyVaultService) listSecrets(w http.ResponseWriter, r *http.Request) {
	vault := r.PathValue("vault")
	// Resolve the vault URI BEFORE opening the rows iterator: the SQLite
	// store runs a single connection, so nested queries deadlock.
	uri := s.vaultURI(r.Context(), vault)
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT name, version, attributes, created_at FROM azure_kv_secrets
		 WHERE workspace = ? AND vault = ? ORDER BY name ASC, created_at DESC`),
		workspacectx.From(r.Context()), vault)
	if err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	defer rows.Close()
	seen := map[string]bool{}
	value := []any{}
	for rows.Next() {
		var name, version, attrsJSON, createdAt string
		if err := rows.Scan(&name, &version, &attrsJSON, &createdAt); err != nil {
			writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
			return
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		attrs := decodeAttrs(attrsJSON)
		value = append(value, map[string]any{
			"id": uri + "secrets/" + name,
			"attributes": map[string]any{
				"enabled":       attrs["enabled"],
				"created":       attrs["created"],
				"updated":       attrs["updated"],
				"recoveryLevel": "Recoverable+Purgeable",
			},
			"contentType": str(attrs, "contentType"),
			"tags":        obj(attrs, "tags"),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"value": value, "nextLink": nil})
}

func (s *keyVaultService) listSecretVersions(w http.ResponseWriter, r *http.Request) {
	vault, name := r.PathValue("vault"), r.PathValue("name")
	uri := s.vaultURI(r.Context(), vault)
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT version, attributes FROM azure_kv_secrets WHERE workspace = ? AND vault = ? AND name = ? ORDER BY created_at DESC`),
		workspacectx.From(r.Context()), vault, name)
	if err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	defer rows.Close()
	value := []any{}
	for rows.Next() {
		var version, attrsJSON string
		if err := rows.Scan(&version, &attrsJSON); err != nil {
			writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
			return
		}
		attrs := decodeAttrs(attrsJSON)
		value = append(value, map[string]any{
			"id": uri + "secrets/" + name + "/" + version,
			"attributes": map[string]any{
				"enabled": attrs["enabled"],
				"created": attrs["created"],
				"updated": attrs["updated"],
			},
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"value": value, "nextLink": nil})
}

func (s *keyVaultService) deleteSecret(w http.ResponseWriter, r *http.Request) {
	vault, name := r.PathValue("vault"), r.PathValue("name")
	res, err := s.store().DB().Exec(s.store().Rebind(
		`DELETE FROM azure_kv_secrets WHERE workspace = ? AND vault = ? AND name = ?`),
		workspacectx.From(r.Context()), vault, name)
	if err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeARMError(w, http.StatusNotFound, "SecretNotFound",
			fmt.Sprintf("A secret with (name/id) %s was not found in this key vault.", name))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- keys (data plane, metadata only) ----

func (s *keyVaultService) createKey(w http.ResponseWriter, r *http.Request) {
	vault, name := r.PathValue("vault"), r.PathValue("name")
	body, err := readJSONBody(r)
	if err != nil {
		writeARMError(w, http.StatusBadRequest, "BadParameter", err.Error())
		return
	}
	s.ensureVault(r.Context(), vault)
	kty := strOr(body, "kty", "RSA")
	keyOps := body["key_ops"]
	if keyOps == nil {
		keyOps = []any{"encrypt", "decrypt", "sign", "verify", "wrapKey", "unwrapKey"}
	}
	unix := s.store().Now(r.Context()).Unix()
	version := shortID()
	uri := s.vaultURI(r.Context(), vault)
	kid := uri + "keys/" + name + "/" + version
	attrs := map[string]any{
		"kid":     kid,
		"kty":     kty,
		"key_ops": keyOps,
		"attributes": map[string]any{
			"enabled":       true,
			"created":       unix,
			"updated":       unix,
			"recoveryLevel": "Recoverable+Purgeable",
		},
	}
	if ks, ok := body["key_size"]; ok {
		attrs["key_size"] = ks
	}
	if crv := str(body, "crv"); crv != "" {
		attrs["crv"] = crv
	}
	now := s.now(r.Context())
	if _, err := s.store().DB().Exec(s.store().Rebind(
		`INSERT INTO azure_kv_keys(workspace, vault, name, attributes, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(workspace, vault, name) DO UPDATE SET attributes=excluded.attributes, updated_at=excluded.updated_at`),
		workspacectx.From(r.Context()), vault, name, mustJSON(attrs), now, now); err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": attrs})
}

func (s *keyVaultService) getKey(w http.ResponseWriter, r *http.Request) {
	vault, name := r.PathValue("vault"), r.PathValue("name")
	var attrsJSON string
	if err := s.store().DB().QueryRow(s.store().Rebind(
		`SELECT attributes FROM azure_kv_keys WHERE workspace = ? AND vault = ? AND name = ?`),
		workspacectx.From(r.Context()), vault, name).Scan(&attrsJSON); err != nil {
		writeARMError(w, http.StatusNotFound, "KeyNotFound",
			fmt.Sprintf("A key with (name/id) %s was not found in this key vault.", name))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": decodeAttrs(attrsJSON)})
}

func (s *keyVaultService) listKeys(w http.ResponseWriter, r *http.Request) {
	vault := r.PathValue("vault")
	uri := s.vaultURI(r.Context(), vault)
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT name, attributes FROM azure_kv_keys WHERE workspace = ? AND vault = ? ORDER BY name`),
		workspacectx.From(r.Context()), vault)
	if err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	defer rows.Close()
	value := []any{}
	for rows.Next() {
		var name, attrsJSON string
		if err := rows.Scan(&name, &attrsJSON); err != nil {
			writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
			return
		}
		attrs := decodeAttrs(attrsJSON)
		value = append(value, map[string]any{
			"kid":        uri + "keys/" + name,
			"attributes": obj(attrs, "attributes"),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"value": value, "nextLink": nil})
}

func (s *keyVaultService) deleteKey(w http.ResponseWriter, r *http.Request) {
	vault, name := r.PathValue("vault"), r.PathValue("name")
	res, err := s.store().DB().Exec(s.store().Rebind(
		`DELETE FROM azure_kv_keys WHERE workspace = ? AND vault = ? AND name = ?`),
		workspacectx.From(r.Context()), vault, name)
	if err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeARMError(w, http.StatusNotFound, "KeyNotFound",
			fmt.Sprintf("A key with (name/id) %s was not found in this key vault.", name))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
