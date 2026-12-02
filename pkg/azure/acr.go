package azure

import (
	"context"
	"errors"
	"net/http"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// acrService implements SPEC §6 Container Registry: ARM control plane for
// registries plus the minimal ACR data plane (/acr/v1/_catalog and
// /acr/v1/{repository} metadata).
type acrService struct {
	base
	registries *armResource
}

func (s *acrService) Name() string { return "containerregistry" }

func (s *acrService) Migrations() []db.Migration { return acrMigrations() }

func newACRService(b base) *acrService {
	s := &acrService{base: b}
	s.registries = &armResource{
		base: b, table: "azure_registries", service: "containerregistry", resType: "registry",
		providerNS: "Microsoft.ContainerRegistry", typePath: "registries",
		afterPut: func(_ context.Context, sub, rg, name string, body, attrs map[string]any) {
			props := obj(attrs, "properties")
			props["loginServer"] = name + ".azurecr.io"
			if _, ok := props["adminUserEnabled"]; !ok {
				props["adminUserEnabled"] = false
			}
			attrs["properties"] = props
			if _, ok := attrs["sku"]; !ok {
				attrs["sku"] = map[string]any{"name": "Basic", "tier": "Basic"}
			}
			// Seed an empty repository list; the data plane reads it.
			if _, ok := props["repositories"]; !ok {
				props["repositories"] = []any{}
			}
		},
	}
	return s
}

func (s *acrService) RegisterHTTP(mux *http.ServeMux) {
	s.registries.register(mux)
	// Data plane (SPEC §6: minimal repository data plane).
	mux.HandleFunc("GET /acr/v1/_catalog", s.catalog)
	mux.HandleFunc("GET /acr/v1/{repo}", s.repository)
	mux.HandleFunc("GET /acr/v1/{repo}/_tags", s.tags)
}

// defaultRegistry returns the first registry (data-plane calls are not
// registry-scoped in this minimal emulation).
func (s *acrService) defaultRegistry(ctx context.Context) (attrsRow, error) {
	rows, err := queryAttrsRows(ctx, s.store(),
		`SELECT name, region, resource_group, attributes FROM azure_registries WHERE workspace = ? ORDER BY name LIMIT 1`,
		workspacectx.From(ctx))
	if err != nil {
		return attrsRow{}, err
	}
	if len(rows) == 0 {
		return attrsRow{}, errNoRegistry
	}
	return rows[0], nil
}

var errNoRegistry = errors.New("no registries")

func (s *acrService) repositories(ctx context.Context) ([]string, error) {
	row, err := s.defaultRegistry(ctx)
	if err != nil {
		return nil, err
	}
	props := obj(decodeAttrs(row.attrs), "properties")
	out := []string{}
	if repos, ok := props["repositories"].([]any); ok {
		for _, r := range repos {
			if name, ok := r.(string); ok {
				out = append(out, name)
			}
		}
	}
	return out, nil
}

func (s *acrService) catalog(w http.ResponseWriter, r *http.Request) {
	repos, err := s.repositories(r.Context())
	if err != nil {
		writeARMError(w, http.StatusNotFound, "RegistryNotFound", "No container registry exists.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"repositories": repos})
}

func (s *acrService) repository(w http.ResponseWriter, r *http.Request) {
	repo := r.PathValue("repo")
	repos, err := s.repositories(r.Context())
	if err != nil {
		writeARMError(w, http.StatusNotFound, "RegistryNotFound", "No container registry exists.")
		return
	}
	for _, existing := range repos {
		if existing == repo {
			writeJSON(w, http.StatusOK, map[string]any{
				"registry":       s.registryName(r.Context()),
				"imageName":      repo,
				"createdTime":    s.now(r.Context()),
				"lastUpdateTime": s.now(r.Context()),
				"manifestCount":  0,
				"tagCount":       0,
				"changeableAttributes": map[string]any{
					"deleteEnabled": true, "writeEnabled": true, "listEnabled": true, "readEnabled": true,
				},
			})
			return
		}
	}
	writeARMError(w, http.StatusNotFound, "RepositoryNotFound",
		"The repository '"+repo+"' was not found.")
}

func (s *acrService) registryName(ctx context.Context) string {
	row, err := s.defaultRegistry(ctx)
	if err != nil {
		return ""
	}
	return row.name
}

func (s *acrService) tags(w http.ResponseWriter, r *http.Request) {
	repo := r.PathValue("repo")
	writeJSON(w, http.StatusOK, map[string]any{
		"registry":  s.registryName(r.Context()),
		"imageName": repo,
		"tags":      []any{},
	})
}
