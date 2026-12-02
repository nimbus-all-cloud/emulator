// Package terraform implements tfstate import/export (SPEC §8.4).
//
// Import parses Terraform state v4 JSON and hydrates both the generic
// resources registry and each owning service's primary table (contract
// addendum A). Export walks the resources registry and emits tfstate v4
// JSON, mapping unknown internal types to null_resource placeholders.
package terraform

import (
	"encoding/json"
	"fmt"
	"strings"
)

// State is a Terraform state file (format version 4). Legacy flat files
// (pre-0.12) with a top-level "modules" array are handled best-effort.
type State struct {
	Version          int             `json:"version"`
	TerraformVersion string          `json:"terraform_version,omitempty"`
	Serial           int             `json:"serial"`
	Lineage          string          `json:"lineage"`
	Outputs          map[string]any  `json:"outputs,omitempty"`
	Resources        []StateResource `json:"resources"`
	Modules          []legacyModule  `json:"modules,omitempty"` // legacy flat state
}

// StateResource is one managed resource block in a state file.
type StateResource struct {
	Module    string          `json:"module,omitempty"`
	Mode      string          `json:"mode"` // "managed" (data sources are ignored on import)
	Type      string          `json:"type"`
	Name      string          `json:"name"`
	Provider  string          `json:"provider"`
	Instances []StateInstance `json:"instances"`
}

// StateInstance is one instance of a resource. Attributes is the full
// provider attribute map; it is stored verbatim.
type StateInstance struct {
	SchemaVersion int            `json:"schema_version,omitempty"`
	Attributes    map[string]any `json:"attributes"`
}

// legacyModule is the pre-v4 flat state layout:
// {"modules": [{"path": ["root"], "resources": {"aws_s3_bucket.b": {...}}}]}.
type legacyModule struct {
	Path      []string                    `json:"path"`
	Resources map[string]legacyTFResource `json:"resources"`
}

type legacyTFResource struct {
	Type    string `json:"type"`
	Primary struct {
		Attributes map[string]any `json:"attributes"`
	} `json:"primary"`
}

// ParseState decodes tfstate JSON. It accepts v4 state and, best-effort,
// legacy flat state (modules[]), which is normalized into v4 resources.
// The version is not rejected: anything that looks like state is parsed.
func ParseState(data []byte) (*State, error) {
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("terraform: invalid state JSON: %w", err)
	}
	if len(st.Resources) == 0 && len(st.Modules) > 0 {
		st.Resources = legacyToV4(st.Modules)
		st.Modules = nil
	}
	if st.Resources == nil {
		st.Resources = []StateResource{}
	}
	return &st, nil
}

// legacyToV4 converts legacy flat modules into v4-style resources.
// Resource keys look like "aws_s3_bucket.mybucket" (or "...[0]").
func legacyToV4(mods []legacyModule) []StateResource {
	byKey := map[string]*StateResource{}
	var order []string
	for _, m := range mods {
		for key, r := range m.Resources {
			typ := r.Type
			name := key
			if i := strings.LastIndex(key, "."); i >= 0 {
				name = key[i+1:]
			}
			name = strings.TrimSuffix(name, "]")
			if i := strings.Index(name, "["); i >= 0 {
				name = name[:i]
			}
			if typ == "" {
				typ = key
				if i := strings.LastIndex(typ, "."); i >= 0 {
					typ = typ[:i]
				}
			}
			k := typ + "." + name
			sr, ok := byKey[k]
			if !ok {
				sr = &StateResource{
					Mode:     "managed",
					Type:     typ,
					Name:     name,
					Provider: "registry.terraform.io/hashicorp/" + providerNamespace(typ),
				}
				byKey[k] = sr
				order = append(order, k)
			}
			sr.Instances = append(sr.Instances, StateInstance{Attributes: r.Primary.Attributes})
		}
	}
	out := make([]StateResource, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	return out
}

// providerNamespace returns the terraform provider namespace prefix for a
// resource type ("aws", "azurerm", "google"), used for legacy normalization.
func providerNamespace(tfType string) string {
	switch {
	case strings.HasPrefix(tfType, "aws_"):
		return "aws"
	case strings.HasPrefix(tfType, "azurerm_"):
		return "azurerm"
	case strings.HasPrefix(tfType, "google_"):
		return "google"
	default:
		return "null"
	}
}
