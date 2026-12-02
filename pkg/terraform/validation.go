package terraform

import (
	"fmt"
	"strings"
)

const (
	supportStatusSupported   = "supported"
	supportStatusUnsupported = "unsupported"
	supportStatusIgnored     = "ignored"
)

// ImportTarget identifies the live Nimbus resource produced by one supported
// Terraform resource type.
type ImportTarget struct {
	Provider string `json:"provider"`
	Service  string `json:"service"`
	Type     string `json:"type"`
}

// StateResourceSupport is the preflight result for one resource block in a
// state file. Counts are kept at resource-block level while Instances reports
// how many live resources that block will create.
type StateResourceSupport struct {
	Address   string        `json:"address"`
	Mode      string        `json:"mode"`
	Type      string        `json:"type"`
	Name      string        `json:"name"`
	Provider  string        `json:"provider"`
	Instances int           `json:"instances"`
	Supported bool          `json:"supported"`
	Status    string        `json:"status"`
	Reason    string        `json:"reason"`
	Target    *ImportTarget `json:"target,omitempty"`
}

// ValidationResult is returned by POST /api/v1/terraform/validate and is
// embedded in import results so clients can present the exact same support
// decision before and after mutation.
type ValidationResult struct {
	Valid               bool                   `json:"valid"`
	CanImport           bool                   `json:"can_import"`
	Total               int                    `json:"total"`
	Supported           int                    `json:"supported"`
	Unsupported         int                    `json:"unsupported"`
	Ignored             int                    `json:"ignored"`
	ImportableInstances int                    `json:"importable_instances"`
	Resources           []StateResourceSupport `json:"resources"`
}

// ValidateState classifies every state resource without mutating emulator
// state. The importer registry remains the single source of truth for support.
func ValidateState(st *State) *ValidationResult {
	result := &ValidationResult{Valid: st != nil, Resources: []StateResourceSupport{}}
	if st == nil {
		return result
	}

	result.Total = len(st.Resources)
	for _, resource := range st.Resources {
		mode := resource.Mode
		if mode == "" {
			mode = "managed"
		}
		instances := effectiveInstanceCount(resource)
		entry := StateResourceSupport{
			Address:   resourceAddress(resource),
			Mode:      mode,
			Type:      resource.Type,
			Name:      resource.Name,
			Provider:  terraformProviderName(resource.Provider, resource.Type),
			Instances: instances,
		}

		if mode != "managed" {
			entry.Status = supportStatusIgnored
			entry.Reason = fmt.Sprintf("Terraform mode %q is read-only or non-managed and is not imported.", mode)
			result.Ignored++
			result.Resources = append(result.Resources, entry)
			continue
		}

		importer := lookupImporter(resource.Type)
		if importer == nil {
			entry.Status = supportStatusUnsupported
			entry.Reason = fmt.Sprintf("No Nimbus Terraform mapping is registered for %s.", resource.Type)
			result.Unsupported++
			result.Resources = append(result.Resources, entry)
			continue
		}

		entry.Provider = importer.Provider
		entry.Supported = true
		entry.Status = supportStatusSupported
		entry.Target = &ImportTarget{Provider: importer.Provider, Service: importer.Service, Type: importer.Type}
		entry.Reason = fmt.Sprintf("Mapped to %s/%s %s.", importer.Provider, importer.Service, importer.Type)
		result.Supported++
		result.ImportableInstances += instances
		result.Resources = append(result.Resources, entry)
	}
	result.CanImport = result.ImportableInstances > 0
	return result
}

func effectiveInstanceCount(resource StateResource) int {
	if len(resource.Instances) == 0 {
		return 1
	}
	return len(resource.Instances)
}

func resourceAddress(resource StateResource) string {
	address := resource.Type
	if resource.Name != "" {
		address += "." + resource.Name
	}
	if resource.Module != "" {
		return resource.Module + "." + address
	}
	return address
}

func terraformProviderName(rawProvider, tfType string) string {
	const registryMarker = "registry.terraform.io/"
	if start := strings.Index(rawProvider, registryMarker); start >= 0 {
		provider := rawProvider[start+len(registryMarker):]
		if end := strings.IndexAny(provider, `"']`); end >= 0 {
			provider = provider[:end]
		}
		provider = strings.TrimSuffix(provider, "]")
		if slash := strings.LastIndex(provider, "/"); slash >= 0 {
			provider = provider[slash+1:]
		}
		if provider != "" {
			return provider
		}
	}
	if underscore := strings.IndexByte(tfType, '_'); underscore > 0 {
		return tfType[:underscore]
	}
	if rawProvider != "" {
		return rawProvider
	}
	return "unknown"
}
