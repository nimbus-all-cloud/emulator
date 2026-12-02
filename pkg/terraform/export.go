package terraform

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

// exportVersion is the terraform_version stamped on exported state.
const exportVersion = "1.6.0"

// Export walks the generic resources registry and emits tfstate v4 JSON.
// Registered terraform types map back to their original type; everything
// else becomes a null_resource with the attributes preserved.
func Export(store *db.Store) (*State, error) {
	return ExportContext(context.Background(), store)
}

// ExportContext emits only resources from the workspace selected in ctx.
// Export remains a backward-compatible default-workspace convenience.
func ExportContext(ctx context.Context, store *db.Store) (*State, error) {
	resources, err := store.ListResourcesContext(ctx, "", "")
	if err != nil {
		return nil, fmt.Errorf("terraform: export: %w", err)
	}
	st := &State{
		Version:          4,
		TerraformVersion: exportVersion,
		Serial:           1,
		Lineage:          newUUID(),
		Outputs:          map[string]any{},
		Resources:        []StateResource{},
	}
	for _, r := range resources {
		st.Resources = append(st.Resources, exportResource(r))
	}
	return st, nil
}

// exportResource converts one registry row into a state resource entry.
func exportResource(r db.Resource) StateResource {
	attrs := map[string]any{}
	if r.Attributes != "" {
		if err := json.Unmarshal([]byte(r.Attributes), &attrs); err != nil {
			attrs = map[string]any{}
		}
	}
	imp := lookupReverse(r.Provider, r.Service, r.Type)
	if imp == nil {
		// Unknown/unmapped internal resource: null_resource placeholder
		// with attributes preserved (SPEC §8.4).
		if attrs == nil {
			attrs = map[string]any{}
		}
		attrs["nimbus_id"] = r.ID
		attrs["nimbus_provider"] = r.Provider
		attrs["nimbus_service"] = r.Service
		attrs["nimbus_type"] = r.Type
		return StateResource{
			Mode:      "managed",
			Type:      "null_resource",
			Name:      sanitizeTFName(r.Name),
			Provider:  "registry.terraform.io/hashicorp/null",
			Instances: []StateInstance{{Attributes: attrs}},
		}
	}
	return StateResource{
		Mode:      "managed",
		Type:      imp.TFType,
		Name:      sanitizeTFName(r.Name),
		Provider:  imp.TFProvider,
		Instances: []StateInstance{{Attributes: attrs}},
	}
}
