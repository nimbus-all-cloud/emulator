package azure

import (
	"context"
	"fmt"
	"net/http"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// armResource is a generic ARM control-plane CRUD implementation for
// resources shaped like
// /subscriptions/{sub}/resourceGroups/{rg}/providers/{NS}/{typePath}/{name}.
// Concrete services (network, containerregistry, functions, aks) supply
// hooks for provider-specific defaults and Docker side effects.
type armResource struct {
	base
	table      string // primary table (addendum A convention)
	service    string // registry service name
	resType    string // registry resource type
	providerNS string // e.g. Microsoft.Network
	typePath   string // e.g. virtualNetworks

	// afterPut may mutate the canonical attributes before persistence
	// (defaults, Docker-backed provisioning). It runs after the base
	// attributes are assembled.
	afterPut func(ctx context.Context, sub, rg, name string, body map[string]any, attrs map[string]any)
	// beforeDelete runs while the stored attributes are still available
	// (container teardown etc.).
	beforeDelete func(ctx context.Context, attrs map[string]any) error
}

func (a *armResource) armType() string { return a.providerNS + "/" + a.typePath }

func (a *armResource) register(mux *http.ServeMux) {
	for _, seg := range []string{"resourceGroups", "resourcegroups"} {
		pfx := fmt.Sprintf("/subscriptions/{sub}/%s/{rg}/providers/%s/%s", seg, a.providerNS, a.typePath)
		mux.HandleFunc("PUT "+pfx+"/{name}", a.put)
		mux.HandleFunc("GET "+pfx+"/{name}", a.get)
		mux.HandleFunc("DELETE "+pfx+"/{name}", a.del)
		mux.HandleFunc("GET "+pfx, a.listRG)
	}
	mux.HandleFunc("GET /subscriptions/{sub}/providers/"+a.providerNS+"/"+a.typePath, a.listSub)
}

func (a *armResource) rowByName(ctx context.Context, name string) (attrsRow, error) {
	return getAttrsRow(ctx, a.store(),
		fmt.Sprintf(`SELECT name, region, resource_group, attributes FROM %s WHERE workspace = ? AND name = ?`, a.table), workspacectx.From(ctx), name)
}

func (a *armResource) put(w http.ResponseWriter, r *http.Request) {
	sub := normalizeSub(r.PathValue("sub"))
	rg := r.PathValue("rg")
	name := r.PathValue("name")
	body, err := readJSONBody(r)
	if err != nil {
		writeARMError(w, http.StatusBadRequest, "InvalidRequestContent", err.Error())
		return
	}
	location := locationOf(body)
	ensureResourceGroup(r.Context(), a.deps, sub, rg, location)

	now := a.now(r.Context())
	created := now
	exists := false
	if row, err := a.rowByName(r.Context(), name); err == nil {
		exists = true
		created = strOr(decodeAttrs(row.attrs), "createdAt", now)
	}

	props := obj(body, "properties")
	props["provisioningState"] = "Succeeded"
	attrs := map[string]any{
		"id":         armID(sub, rg, a.providerNS, a.typePath, name),
		"name":       name,
		"type":       a.armType(),
		"location":   location,
		"tags":       obj(body, "tags"),
		"properties": props,
		"createdAt":  created,
	}
	if kind := str(body, "kind"); kind != "" {
		attrs["kind"] = kind
	}
	if sku, ok := body["sku"]; ok {
		attrs["sku"] = sku
	}
	if a.afterPut != nil {
		a.afterPut(r.Context(), sub, rg, name, body, attrs)
	}
	attrsJSON := mustJSON(attrs)
	if _, err := a.store().DB().Exec(a.store().Rebind(fmt.Sprintf(
		`INSERT INTO %s(workspace, name, resource_group, region, attributes, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(workspace, name) DO UPDATE SET resource_group=excluded.resource_group,
			region=excluded.region, attributes=excluded.attributes, updated_at=excluded.updated_at`,
		a.table)), workspacectx.From(r.Context()), name, rg, location, attrsJSON, created, now); err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	if err := a.store().RegisterResourceContext(r.Context(), resourceFor(a.service, a.resType, name, location, attrsJSON)); err != nil {
		compensateRejectedResource(r.Context(), a.store(), a.table, name, a.log())
		a.log().Warn("azure: register resource failed", "type", a.resType, "name", name, "err", err)
	}
	status := http.StatusCreated
	if exists {
		status = http.StatusOK
	}
	writeJSON(w, status, attrs)
}

func (a *armResource) get(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	row, err := a.rowByName(r.Context(), name)
	if err != nil {
		writeARMError(w, http.StatusNotFound, "ResourceNotFound",
			fmt.Sprintf("The Resource '%s/%s' under resource group '%s' was not found.",
				a.armType(), name, r.PathValue("rg")))
		return
	}
	writeJSON(w, http.StatusOK, canonicalize(decodeAttrs(row.attrs), row.name, row.region, row.rg, a.armType()))
}

func (a *armResource) del(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	found, err := a.deleteStored(r.Context(), name)
	if err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	if !found {
		writeARMError(w, http.StatusNotFound, "ResourceNotFound",
			fmt.Sprintf("The Resource '%s/%s' under resource group '%s' was not found.",
				a.armType(), name, r.PathValue("rg")))
		return
	}
	if err := a.store().DeregisterResourceContext(r.Context(), "azure", a.service, a.resType, name); err != nil {
		a.log().Warn("azure: deregister resource failed", "type", a.resType, "name", name, "err", err)
	}
	w.WriteHeader(http.StatusOK)
}

// deleteStored removes provider-owned state but deliberately leaves the
// canonical resource registry row to its caller. That lets both the native
// ARM route and the dashboard admin route share identical lifecycle cleanup.
func (a *armResource) deleteStored(ctx context.Context, name string) (bool, error) {
	row, err := a.rowByName(ctx, name)
	if isNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if a.beforeDelete != nil {
		if err := a.beforeDelete(ctx, decodeAttrs(row.attrs)); err != nil {
			return true, err
		}
	}
	if _, err := a.store().DB().ExecContext(ctx, a.store().Rebind(
		fmt.Sprintf(`DELETE FROM %s WHERE workspace = ? AND name = ?`, a.table)), workspacectx.From(ctx), name); err != nil {
		return true, err
	}
	return true, nil
}

func (a *armResource) listRG(w http.ResponseWriter, r *http.Request) {
	a.list(r.Context(), w, fmt.Sprintf(
		`SELECT name, region, resource_group, attributes FROM %s WHERE workspace = ? AND resource_group = ? ORDER BY name`, a.table),
		workspacectx.From(r.Context()), r.PathValue("rg"))
}

func (a *armResource) listSub(w http.ResponseWriter, r *http.Request) {
	a.list(r.Context(), w, fmt.Sprintf(
		`SELECT name, region, resource_group, attributes FROM %s WHERE workspace = ? ORDER BY name`, a.table), workspacectx.From(r.Context()))
}

func (a *armResource) list(ctx context.Context, w http.ResponseWriter, query string, args ...any) {
	rows, err := queryAttrsRows(ctx, a.store(), query, args...)
	if err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	value := make([]any, 0, len(rows))
	for _, row := range rows {
		value = append(value, canonicalize(decodeAttrs(row.attrs), row.name, row.region, row.rg, a.armType()))
	}
	writeJSON(w, http.StatusOK, map[string]any{"value": value})
}
