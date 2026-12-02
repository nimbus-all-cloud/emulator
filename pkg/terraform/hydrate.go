package terraform

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// HydrationResourceID resolves the exact generic-registry ID a normalized
// resource will use. Expanded AWS families retain their region/partition
// qualifier so replication cannot collapse independent regional resources.
func HydrationResourceID(resource db.Resource) string {
	if resource.ID != "" {
		return resource.ID
	}
	imp := lookupReverse(resource.Provider, resource.Service, resource.Type)
	if imp == nil || !imp.RegionQualified {
		return db.ResourceID(resource.Provider, resource.Service, resource.Type, resource.Name)
	}
	attributes := map[string]any{}
	_ = json.Unmarshal([]byte(resource.Attributes), &attributes)
	region := resource.Region
	if region == "" {
		region = imp.region(attributes)
	}
	if region == "" {
		region = "us-east-1"
	}
	partition := awsPartition(region, attributes)
	return db.ResourceID(resource.Provider, resource.Service, resource.Type, resource.Name+"@"+partition+":"+region)
}

// HydrateResourceContext writes a normalized inventory resource into the
// generic registry and, when a Terraform reverse mapping exists, its native
// service table. registryOnly reports whether no native table was available.
func HydrateResourceContext(ctx context.Context, store *db.Store, resource db.Resource) (resourceID string, registryOnly bool, err error) {
	if store == nil {
		return "", false, fmt.Errorf("terraform: store is required")
	}
	resource.ID = HydrationResourceID(resource)
	resourceID = resource.ID
	imp := lookupReverse(resource.Provider, resource.Service, resource.Type)
	attributes := map[string]any{}
	if resource.Attributes != "" {
		if err := json.Unmarshal([]byte(resource.Attributes), &attributes); err != nil {
			return "", false, fmt.Errorf("terraform: resource attributes must be JSON: %w", err)
		}
	}
	if imp != nil && imp.RegionQualified {
		if resource.Region == "" {
			resource.Region = imp.region(attributes)
		}
		if resource.Region == "" {
			resource.Region = "us-east-1"
		}
		if _, ok := attributes["Region"]; !ok {
			attributes["Region"] = resource.Region
		}
		if _, ok := attributes["Partition"]; !ok {
			attributes["Partition"] = awsPartition(resource.Region, attributes)
		}
		raw, marshalErr := json.Marshal(attributes)
		if marshalErr != nil {
			return "", false, marshalErr
		}
		resource.Attributes = string(raw)
	}
	prior, err := store.GetResourceContext(ctx, resource.ID)
	if err != nil {
		return "", false, err
	}
	if err := store.RegisterResourceContext(ctx, resource); err != nil {
		return "", false, err
	}
	if imp == nil || imp.RegistryOnly {
		return resource.ID, true, nil
	}
	if err := upsertPrimary(ctx, store, imp, resource.Name, resource.Region, imp.resourceGroup(attributes), resource.Attributes); err != nil {
		// Registry writes are governed and therefore cannot share the service
		// table transaction. Restore the prior row on the exceptional native
		// write failure so callers never observe a half-hydrated mirror.
		if prior == nil {
			_ = store.DeregisterResourceIDContext(ctx, resource.ID)
		} else {
			_ = store.RegisterResourceContext(ctx, *prior)
		}
		return "", false, fmt.Errorf("terraform: hydrate %s (%s): %w", imp.TFType, resource.Name, err)
	}
	return resource.ID, false, nil
}

// RemoveHydratedResourceContext removes an exact source-owned mirror from its
// native table (when mapped), generic registry, and topology links.
func RemoveHydratedResourceContext(ctx context.Context, store *db.Store, resourceID string) error {
	resource, err := store.GetResourceContext(ctx, resourceID)
	if err != nil || resource == nil {
		return err
	}
	if imp := lookupReverse(resource.Provider, resource.Service, resource.Type); imp != nil && !imp.RegistryOnly {
		if _, err := store.DB().ExecContext(ctx, store.Rebind(`DELETE FROM `+imp.Table+` WHERE workspace=? AND name=?`),
			workspacectx.From(ctx), resource.Name); err != nil {
			return fmt.Errorf("terraform: remove native %s: %w", resourceID, err)
		}
	}
	if err := store.DeregisterResourceIDContext(ctx, resourceID); err != nil {
		return err
	}
	return store.RemoveLinksForContext(ctx, resourceID)
}
