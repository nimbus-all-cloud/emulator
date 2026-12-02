package azure

import (
	"fmt"
	"net/http"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// resourceGroupService implements SPEC §6 Resource Groups:
// PUT/GET/DELETE/LIST /subscriptions/{sub}/resourceGroups[/{rg}].
// Both casings of the "resourceGroups" segment are accepted (ARM is
// case-insensitive; Go ServeMux patterns are not).
type resourceGroupService struct {
	base
}

func (s *resourceGroupService) Name() string { return "resourcegroups" }

func (s *resourceGroupService) Migrations() []db.Migration { return resourceGroupMigrations() }

func (s *resourceGroupService) RegisterHTTP(mux *http.ServeMux) {
	for _, seg := range []string{"resourceGroups", "resourcegroups"} {
		mux.HandleFunc(fmt.Sprintf("PUT /subscriptions/{sub}/%s/{rg}", seg), s.put)
		mux.HandleFunc(fmt.Sprintf("GET /subscriptions/{sub}/%s/{rg}", seg), s.get)
		mux.HandleFunc(fmt.Sprintf("DELETE /subscriptions/{sub}/%s/{rg}", seg), s.del)
		mux.HandleFunc(fmt.Sprintf("HEAD /subscriptions/{sub}/%s/{rg}", seg), s.head)
		mux.HandleFunc(fmt.Sprintf("GET /subscriptions/{sub}/%s", seg), s.list)
	}
}

func (s *resourceGroupService) put(w http.ResponseWriter, r *http.Request) {
	sub := normalizeSub(r.PathValue("sub"))
	rg := r.PathValue("rg")
	body, err := readJSONBody(r)
	if err != nil {
		writeARMError(w, http.StatusBadRequest, "InvalidRequestContent",
			"Request body must be a JSON object: "+err.Error())
		return
	}
	location := locationOf(body)
	tags := obj(body, "tags")
	now := s.now(r.Context())

	st := s.store()
	var created string
	exists := true
	if err := st.DB().QueryRow(st.Rebind(
		`SELECT created_at FROM azure_resource_groups WHERE workspace = ? AND name = ?`), workspacectx.From(r.Context()), rg).Scan(&created); err != nil {
		exists = false
		created = now
	}

	attrs := map[string]any{
		"id":       fmt.Sprintf("/subscriptions/%s/resourceGroups/%s", sub, rg),
		"name":     rg,
		"type":     "Microsoft.Resources/resourceGroups",
		"location": location,
		"tags":     tags,
		"properties": map[string]any{
			"provisioningState": "Succeeded",
		},
	}
	if exists {
		// Preserve the prior provisioning properties on update when omitted.
		var prior string
		if err := st.DB().QueryRow(st.Rebind(
			`SELECT attributes FROM azure_resource_groups WHERE workspace = ? AND name = ?`), workspacectx.From(r.Context()), rg).Scan(&prior); err == nil {
			p := decodeAttrs(prior)
			if mp := obj(p, "properties"); len(mp) > 0 {
				attrs["properties"] = mp
			}
		}
	}
	attrsJSON := mustJSON(attrs)
	if _, err := st.DB().Exec(st.Rebind(
		`INSERT INTO azure_resource_groups(workspace, name, region, attributes, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(workspace, name) DO UPDATE SET region=excluded.region,
			attributes=excluded.attributes, updated_at=excluded.updated_at`),
		workspacectx.From(r.Context()), rg, location, attrsJSON, created, now); err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	if err := st.RegisterResourceContext(r.Context(), db.Resource{
		Provider: "azure", Service: "resourcegroups", Type: "resource_group",
		Name: rg, Region: location, Attributes: attrsJSON,
	}); err != nil {
		compensateRejectedResource(r.Context(), st, "azure_resource_groups", rg, s.log())
		s.log().Warn("azure: register resource group failed", "rg", rg, "err", err)
	}
	status := http.StatusCreated
	if exists {
		status = http.StatusOK
	}
	writeJSON(w, status, attrs)
}

func (s *resourceGroupService) get(w http.ResponseWriter, r *http.Request) {
	rg := r.PathValue("rg")
	row, err := getAttrsRow(r.Context(), s.store(),
		`SELECT name, region, '' AS resource_group, attributes FROM azure_resource_groups WHERE workspace = ? AND name = ?`, workspacectx.From(r.Context()), rg)
	if err != nil {
		writeARMError(w, http.StatusNotFound, "ResourceGroupNotFound",
			fmt.Sprintf("Resource group '%s' could not be found.", rg))
		return
	}
	writeJSON(w, http.StatusOK, canonicalize(decodeAttrs(row.attrs), row.name, row.region, "", "Microsoft.Resources/resourceGroups"))
}

func (s *resourceGroupService) head(w http.ResponseWriter, r *http.Request) {
	rg := r.PathValue("rg")
	var count int
	if err := s.store().DB().QueryRow(s.store().Rebind(
		`SELECT COUNT(1) FROM azure_resource_groups WHERE workspace = ? AND name = ?`), workspacectx.From(r.Context()), rg).Scan(&count); err != nil || count == 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *resourceGroupService) del(w http.ResponseWriter, r *http.Request) {
	rg := r.PathValue("rg")
	res, err := s.store().DB().Exec(s.store().Rebind(
		`DELETE FROM azure_resource_groups WHERE workspace = ? AND name = ?`), workspacectx.From(r.Context()), rg)
	if err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeARMError(w, http.StatusNotFound, "ResourceGroupNotFound",
			fmt.Sprintf("Resource group '%s' could not be found.", rg))
		return
	}
	if err := s.store().DeregisterResourceContext(r.Context(), "azure", "resourcegroups", "resource_group", rg); err != nil {
		s.log().Warn("azure: deregister resource group failed", "rg", rg, "err", err)
	}
	w.WriteHeader(http.StatusOK)
}

func (s *resourceGroupService) list(w http.ResponseWriter, r *http.Request) {
	rows, err := queryAttrsRows(r.Context(), s.store(),
		`SELECT name, region, '' AS resource_group, attributes FROM azure_resource_groups WHERE workspace = ? ORDER BY name`, workspacectx.From(r.Context()))
	if err != nil {
		writeARMError(w, http.StatusInternalServerError, "InternalServerError", err.Error())
		return
	}
	value := make([]any, 0, len(rows))
	for _, row := range rows {
		value = append(value, canonicalize(decodeAttrs(row.attrs), row.name, row.region, "", "Microsoft.Resources/resourceGroups"))
	}
	writeJSON(w, http.StatusOK, map[string]any{"value": value})
}
