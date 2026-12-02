// Package inventorycollect converts official cloud CLI inventory responses
// into Nimbus's provider-neutral fidelity inventory contract.
package inventorycollect

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/nimbus-all-cloud/emulator/pkg/fidelity"
)

var normalizedPart = regexp.MustCompile(`[^a-z0-9._-]+`)
var normalizedRegion = regexp.MustCompile(`[^a-z0-9-]+`)

const maxInventoryResources = 10_000

func Normalize(provider string, raw []byte, defaultRegion string) (fidelity.Inventory, error) {
	var resources []fidelity.InventoryResource
	var err error
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "aws":
		resources, err = parseAWS(raw, defaultRegion)
	case "azure":
		resources, err = parseAzure(raw)
	case "gcp":
		resources, err = parseGCP(raw)
	default:
		return fidelity.Inventory{}, errors.New("provider must be aws, azure, or gcp")
	}
	if err != nil {
		return fidelity.Inventory{}, err
	}
	if len(resources) > maxInventoryResources {
		return fidelity.Inventory{}, fmt.Errorf("inventory exceeds %d resources", maxInventoryResources)
	}
	seen := make(map[string]bool, len(resources))
	for index, resource := range resources {
		if err := validateIdentity(index, resource); err != nil {
			return fidelity.Inventory{}, err
		}
		if seen[resource.ExternalID] {
			return fidelity.Inventory{}, fmt.Errorf("resources[%d] duplicates external_id %q", index, resource.ExternalID)
		}
		seen[resource.ExternalID] = true
	}
	sort.Slice(resources, func(i, j int) bool { return resources[i].ExternalID < resources[j].ExternalID })
	return fidelity.Inventory{Format: "nimbus-inventory-v1", GeneratedAt: time.Now().UTC().Format(time.RFC3339), Resources: resources}, nil
}

func safePart(value, fallback string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.Trim(normalizedPart.ReplaceAllString(value, "_"), "._-")
	if value == "" {
		return fallback
	}
	if len(value) > 127 {
		value = value[:127]
	}
	return value
}

func safeRegion(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.Trim(normalizedRegion.ReplaceAllString(value, ""), "-")
	if len(value) > 127 {
		value = value[:127]
	}
	return value
}

func validateIdentity(index int, resource fidelity.InventoryResource) error {
	for field, value := range map[string]string{
		"external_id": resource.ExternalID, "name": resource.Name,
		"service": resource.Service, "type": resource.Type, "region": resource.Region,
	} {
		maximum := 128
		if field == "external_id" || field == "name" {
			maximum = 1024
		}
		if (field != "region" && strings.TrimSpace(value) == "") || len(value) > maximum ||
			strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return fmt.Errorf("resources[%d].%s is empty, oversized, or contains control characters", index, field)
		}
	}
	return nil
}

func parseAWS(raw []byte, defaultRegion string) ([]fidelity.InventoryResource, error) {
	var response struct {
		Resources []struct {
			ARN string `json:"ResourceARN"`
		} `json:"ResourceTagMappingList"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, fmt.Errorf("decode AWS Resource Groups Tagging API output: %w", err)
	}
	result := make([]fidelity.InventoryResource, 0, len(response.Resources))
	for index, item := range response.Resources {
		parts := strings.SplitN(strings.TrimSpace(item.ARN), ":", 6)
		if len(parts) != 6 || parts[0] != "arn" || parts[2] == "" || parts[5] == "" {
			return nil, fmt.Errorf("ResourceTagMappingList[%d].ResourceARN is invalid", index)
		}
		service := awsService(parts[2])
		kind, name := splitAWSResource(service, parts[5])
		region := safeRegion(parts[3])
		if region == "" {
			region = safeRegion(defaultRegion)
		}
		result = append(result, fidelity.InventoryResource{
			ExternalID: item.ARN, Provider: "aws", Service: safePart(service, "resource"),
			Type: safePart(kind, "resource"), Name: strings.TrimSpace(name), Region: region,
			Attributes: map[string]any{},
		})
	}
	return result, nil
}

func awsService(service string) string {
	switch strings.ToLower(service) {
	case "elasticloadbalancing":
		return "elbv2"
	case "states":
		return "stepfunctions"
	case "execute-api":
		return "apigateway"
	default:
		return service
	}
}

func splitResource(value string) (string, string) {
	if kind, name, found := strings.Cut(value, "/"); found {
		return kind, name
	}
	if kind, name, found := strings.Cut(value, ":"); found {
		return kind, name
	}
	return "resource", value
}

func splitAWSResource(service, value string) (string, string) {
	kind, name := splitResource(value)
	if kind != "resource" {
		return kind, name
	}
	switch service {
	case "s3":
		return "bucket", name
	case "dynamodb":
		return "table", name
	case "lambda":
		return "function", name
	case "sqs":
		return "queue", name
	case "sns":
		return "topic", name
	default:
		return kind, name
	}
}

func parseAzure(raw []byte) ([]fidelity.InventoryResource, error) {
	var response []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Type     string `json:"type"`
		Location string `json:"location"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, fmt.Errorf("decode Azure resource list output: %w", err)
	}
	result := make([]fidelity.InventoryResource, 0, len(response))
	for index, item := range response {
		if strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.Name) == "" || strings.TrimSpace(item.Type) == "" {
			return nil, fmt.Errorf("resources[%d] must include id, name, and type", index)
		}
		service, kind := azureType(item.Type)
		result = append(result, fidelity.InventoryResource{
			ExternalID: item.ID, Provider: "azure", Service: service, Type: kind,
			Name: item.Name, Region: safeRegion(item.Location), Attributes: map[string]any{},
		})
	}
	return result, nil
}

func azureType(value string) (string, string) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	mapping := map[string][2]string{
		"microsoft.resources/resourcegroups":                        {"resourcegroups", "resource_group"},
		"microsoft.storage/storageaccounts":                         {"blob", "account"},
		"microsoft.storage/storageaccounts/blobservices/containers": {"blob", "container"},
		"microsoft.keyvault/vaults":                                 {"keyvault", "vault"},
		"microsoft.containerregistry/registries":                    {"containerregistry", "registry"},
		"microsoft.containerservice/managedclusters":                {"aks", "cluster"},
		"microsoft.network/virtualnetworks":                         {"network", "virtual_network"},
		"microsoft.web/sites":                                       {"functions", "function_app"},
	}
	if found, ok := mapping[normalized]; ok {
		return found[0], found[1]
	}
	parts := strings.Split(normalized, "/")
	service := safePart(parts[0], "resource")
	kind := "resource"
	if len(parts) > 1 {
		kind = safePart(parts[len(parts)-1], "resource")
	}
	return service, kind
}

func parseGCP(raw []byte) ([]fidelity.InventoryResource, error) {
	var response []struct {
		Name        string `json:"name"`
		AssetType   string `json:"assetType"`
		Location    string `json:"location"`
		DisplayName string `json:"displayName"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, fmt.Errorf("decode Google Cloud Asset Inventory output: %w", err)
	}
	result := make([]fidelity.InventoryResource, 0, len(response))
	for index, item := range response {
		if strings.TrimSpace(item.Name) == "" || strings.TrimSpace(item.AssetType) == "" {
			return nil, fmt.Errorf("results[%d] must include name and assetType", index)
		}
		service, kind := gcpType(item.AssetType)
		name := strings.TrimSpace(item.DisplayName)
		if name == "" {
			segments := strings.Split(strings.TrimRight(item.Name, "/"), "/")
			name = segments[len(segments)-1]
		}
		result = append(result, fidelity.InventoryResource{
			ExternalID: item.Name, Provider: "gcp", Service: service, Type: kind,
			Name: name, Region: safeRegion(item.Location), Attributes: map[string]any{},
		})
	}
	return result, nil
}

func gcpType(value string) (string, string) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	mapping := map[string][2]string{
		"storage.googleapis.com/bucket":       {"storage", "bucket"},
		"pubsub.googleapis.com/topic":         {"pubsub", "topic"},
		"sqladmin.googleapis.com/instance":    {"sql", "sql_instance"},
		"container.googleapis.com/cluster":    {"gke", "cluster"},
		"run.googleapis.com/service":          {"run", "service"},
		"firestore.googleapis.com/database":   {"firestore", "database"},
		"secretmanager.googleapis.com/secret": {"secretmanager", "secret"},
	}
	if found, ok := mapping[normalized]; ok {
		return found[0], found[1]
	}
	serviceType := strings.SplitN(normalized, "/", 2)
	service := strings.TrimSuffix(serviceType[0], ".googleapis.com")
	kind := "resource"
	if len(serviceType) == 2 {
		kind = serviceType[1]
	}
	return safePart(service, "resource"), safePart(kind, "resource")
}
