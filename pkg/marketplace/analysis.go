package marketplace

import (
	"encoding/json"
	"math"
	"sort"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/cost"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	nimbusterraform "github.com/nimbus-all-cloud/emulator/pkg/terraform"
)

const (
	ResourceSupported   = "supported"
	ResourceUnsupported = "unsupported"
	ResourceLocal       = "local"
)

type AnalyzedResource struct {
	Address   string                        `json:"address"`
	Type      string                        `json:"type"`
	Name      string                        `json:"name"`
	Status    string                        `json:"status"`
	Reason    string                        `json:"reason"`
	Target    *nimbusterraform.ImportTarget `json:"target,omitempty"`
	Monthly   float64                       `json:"monthly"`
	CostNotes string                        `json:"cost_notes,omitempty"`
}

type Compatibility struct {
	Basis       string             `json:"basis"`
	Total       int                `json:"total"`
	Supported   int                `json:"supported"`
	Unsupported int                `json:"unsupported"`
	Local       int                `json:"local"`
	Percentage  float64            `json:"percentage"`
	Resources   []AnalyzedResource `json:"resources"`
}

type CostPrediction struct {
	Basis        string              `json:"basis"`
	Currency     string              `json:"currency"`
	TotalMonthly float64             `json:"total_monthly"`
	PerProvider  map[string]float64  `json:"per_provider"`
	PerService   map[string]float64  `json:"per_service"`
	PerResource  []cost.ResourceCost `json:"per_resource"`
	Unpriced     int                 `json:"unpriced"`
	Assumptions  []string            `json:"assumptions"`
}

type resourceSpec struct {
	Address string
	Type    string
	Name    string
	Values  map[string]any
}

func analyzeDeclared(resources []ModuleResource) (Compatibility, CostPrediction) {
	specs := make([]resourceSpec, 0, len(resources))
	for _, resource := range resources {
		address := resource.Type + "." + resource.Name
		specs = append(specs, resourceSpec{Address: address, Type: resource.Type, Name: resource.Name})
	}
	return analyzeResources("registry metadata", specs)
}

func analyzeResources(basis string, specs []resourceSpec) (Compatibility, CostPrediction) {
	compatibility := Compatibility{Basis: basis, Resources: []AnalyzedResource{}}
	prediction := CostPrediction{
		Basis: basis, Currency: "USD", PerProvider: map[string]float64{},
		PerService: map[string]float64{}, PerResource: []cost.ResourceCost{},
		Assumptions: []string{
			"Nimbus uses simplified static list prices rather than a cloud-provider billing quote.",
			"Hourly resources assume 730 hours/month; storage defaults to 5 GB when the plan has no known size.",
			"Registry-metadata forecasts count each declared resource block once; a successful plan refines conditional counts and input-dependent sizes.",
		},
	}
	for _, spec := range specs {
		if strings.TrimSpace(spec.Type) == "" {
			continue
		}
		name := spec.Name
		if name == "" {
			name = "resource"
		}
		entry := AnalyzedResource{Address: spec.Address, Type: spec.Type, Name: name}
		if localTerraformResource(spec.Type) {
			entry.Status = ResourceLocal
			entry.Reason = "Local Terraform helper; no cloud emulator API is required."
			compatibility.Local++
			compatibility.Resources = append(compatibility.Resources, entry)
			continue
		}
		state := &nimbusterraform.State{Resources: []nimbusterraform.StateResource{{
			Mode: "managed", Type: spec.Type, Name: name,
			Instances: []nimbusterraform.StateInstance{{Attributes: spec.Values}},
		}}}
		validation := nimbusterraform.ValidateState(state)
		if len(validation.Resources) == 0 || !validation.Resources[0].Supported {
			entry.Status = ResourceUnsupported
			entry.Reason = "Nimbus has no Terraform-to-emulator mapping for this cloud resource type."
			if len(validation.Resources) > 0 && validation.Resources[0].Reason != "" {
				entry.Reason = validation.Resources[0].Reason
			}
			compatibility.Unsupported++
			compatibility.Resources = append(compatibility.Resources, entry)
			continue
		}

		support := validation.Resources[0]
		entry.Status = ResourceSupported
		entry.Reason = support.Reason
		entry.Target = support.Target
		compatibility.Supported++
		attributes, _ := json.Marshal(spec.Values)
		resourceCost, err := cost.EstimateResource(db.Resource{
			ID:       support.Target.Provider + "/" + support.Target.Service + "/" + support.Target.Type + "/" + name,
			Provider: support.Target.Provider, Service: support.Target.Service,
			Type: support.Target.Type, Name: name, Attributes: string(attributes),
		})
		if err == nil {
			resourceCost.ID = spec.Address
			entry.Monthly = resourceCost.Monthly
			entry.CostNotes = resourceCost.Notes
			prediction.TotalMonthly += resourceCost.Monthly
			prediction.PerProvider[resourceCost.Provider] += resourceCost.Monthly
			prediction.PerService[resourceCost.Provider+"/"+resourceCost.Service] += resourceCost.Monthly
			prediction.PerResource = append(prediction.PerResource, resourceCost)
			if resourceCost.Monthly == 0 && strings.Contains(resourceCost.Notes, "no pricing entry") {
				prediction.Unpriced++
			}
		}
		compatibility.Resources = append(compatibility.Resources, entry)
	}
	compatibility.Total = compatibility.Supported + compatibility.Unsupported + compatibility.Local
	cloudTotal := compatibility.Supported + compatibility.Unsupported
	if cloudTotal == 0 {
		compatibility.Percentage = 100
	} else {
		compatibility.Percentage = round2(float64(compatibility.Supported) * 100 / float64(cloudTotal))
	}
	prediction.TotalMonthly = round4(prediction.TotalMonthly)
	for key, value := range prediction.PerProvider {
		prediction.PerProvider[key] = round4(value)
	}
	for key, value := range prediction.PerService {
		prediction.PerService[key] = round4(value)
	}
	sort.SliceStable(compatibility.Resources, func(i, j int) bool {
		return compatibility.Resources[i].Address < compatibility.Resources[j].Address
	})
	sort.SliceStable(prediction.PerResource, func(i, j int) bool {
		if prediction.PerResource[i].Monthly != prediction.PerResource[j].Monthly {
			return prediction.PerResource[i].Monthly > prediction.PerResource[j].Monthly
		}
		return prediction.PerResource[i].ID < prediction.PerResource[j].ID
	})
	return compatibility, prediction
}

func localTerraformResource(resourceType string) bool {
	prefix, _, found := strings.Cut(strings.ToLower(resourceType), "_")
	if !found {
		return false
	}
	switch prefix {
	case "null", "random", "time", "tls", "local", "archive", "external", "terraform", "modtm", "azapi", "kubernetes":
		return true
	default:
		return false
	}
}

func round2(value float64) float64 { return math.Round(value*100) / 100 }
func round4(value float64) float64 { return math.Round(value*1e4) / 1e4 }
