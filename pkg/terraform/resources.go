package terraform

import (
	"encoding/json"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

// ResourcesFromState returns the db.Resource rows that Import would hydrate
// from a parsed Terraform state file, without touching the store. It is the
// read-only counterpart to Import and is used by the cost engine to price a
// state file that has been uploaded to one of the emulated object stores.
//
// Skipped enumerates resource blocks that would not be imported: non-managed
// modes (data sources, etc.) and types with no registered importer mapping.
// Counts in Skipped are instance counts, mirroring Import's reporting.
func ResourcesFromState(st *State) (resources []db.Resource, skipped []SkippedResource) {
	if st == nil {
		return resources, skipped
	}
	for _, r := range st.Resources {
		if r.Mode != "" && r.Mode != "managed" {
			skipped = append(skipped, SkippedResource{
				Address:   resourceAddress(r),
				Provider:  terraformProviderName(r.Provider, r.Type),
				Type:      r.Type,
				Name:      r.Name,
				Instances: effectiveInstanceCount(r),
				Reason:    "Terraform mode \"" + r.Mode + "\" is not imported.",
			})
			continue
		}
		imp := lookupImporter(r.Type)
		if imp == nil {
			skipped = append(skipped, SkippedResource{
				Address:   resourceAddress(r),
				Provider:  terraformProviderName(r.Provider, r.Type),
				Type:      r.Type,
				Name:      r.Name,
				Instances: effectiveInstanceCount(r),
				Reason:    "No Nimbus Terraform mapping is registered for " + r.Type + ".",
			})
			continue
		}
		instances := r.Instances
		if len(instances) == 0 {
			instances = []StateInstance{{Attributes: map[string]any{}}}
		}
		for _, inst := range instances {
			resources = append(resources, mapResource(imp, r.Name, inst.Attributes))
		}
	}
	return resources, skipped
}

// mapResource resolves a Terraform resource instance into the generic registry
// row Import persists (and the cost engine prices). It is the single source of
// truth for the attribute->name/region mapping shared by import and estimate.
func mapResource(imp *Importer, label string, attrs map[string]any) db.Resource {
	if attrs == nil {
		attrs = map[string]any{}
	}
	name := imp.name(attrs, label)
	region := imp.region(attrs)
	partition := ""
	if imp.RegionQualified {
		if region == "" {
			region = "us-east-1"
		}
		partition = awsPartition(region, attrs)
		if _, ok := attrs["Region"]; !ok {
			attrs["Region"] = region
		}
		if _, ok := attrs["Partition"]; !ok {
			attrs["Partition"] = partition
		}
	}
	attrsJSON, err := json.Marshal(attrs)
	if err != nil {
		attrsJSON = []byte("{}")
	}
	resource := db.Resource{
		Provider:   imp.Provider,
		Service:    imp.Service,
		Type:       imp.Type,
		Name:       name,
		Region:     region,
		Attributes: string(attrsJSON),
	}
	if imp.RegionQualified {
		resource.ID = db.ResourceID(imp.Provider, imp.Service, imp.Type, name+"@"+partition+":"+region)
	} else {
		resource.ID = db.ResourceID(imp.Provider, imp.Service, imp.Type, name)
	}
	return resource
}
