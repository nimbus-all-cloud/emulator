package inventorycollect

import (
	"strings"
	"testing"
)

func TestNormalizeProviderInventories(t *testing.T) {
	tests := []struct {
		provider, raw, region, service, kind, name string
	}{
		{"aws", `{"ResourceTagMappingList":[{"ResourceARN":"arn:aws:eks:us-east-2:123456789012:cluster/demo"}]}`, "us-east-1", "eks", "cluster", "demo"},
		{"azure", `[{"id":"/subscriptions/x/resourceGroups/rg/providers/Microsoft.ContainerService/managedClusters/demo","name":"demo","type":"Microsoft.ContainerService/managedClusters","location":"East US"}]`, "", "aks", "cluster", "demo"},
		{"gcp", `[{"name":"//container.googleapis.com/projects/p/locations/us-central1/clusters/demo","assetType":"container.googleapis.com/Cluster","location":"us-central1","displayName":"demo"}]`, "", "gke", "cluster", "demo"},
	}
	for _, test := range tests {
		t.Run(test.provider, func(t *testing.T) {
			inventory, err := Normalize(test.provider, []byte(test.raw), test.region)
			if err != nil {
				t.Fatal(err)
			}
			if inventory.Format != "nimbus-inventory-v1" || len(inventory.Resources) != 1 {
				t.Fatalf("inventory = %#v", inventory)
			}
			resource := inventory.Resources[0]
			if resource.Provider != test.provider || resource.Service != test.service || resource.Type != test.kind || resource.Name != test.name {
				t.Fatalf("resource = %#v", resource)
			}
			if test.provider == "azure" && resource.Region != "eastus" {
				t.Fatalf("azure region = %q, want eastus", resource.Region)
			}
			if len(resource.Attributes) != 0 {
				t.Fatalf("collector must omit cloud metadata by default: %#v", resource.Attributes)
			}
		})
	}
}

func TestNormalizeAWSGlobalResourceKind(t *testing.T) {
	inventory, err := Normalize("aws", []byte(`{"ResourceTagMappingList":[{"ResourceARN":"arn:aws:s3:::demo"}]}`), "us-east-1")
	if err != nil {
		t.Fatal(err)
	}
	resource := inventory.Resources[0]
	if resource.Service != "s3" || resource.Type != "bucket" || resource.Name != "demo" || resource.Region != "us-east-1" {
		t.Fatalf("resource = %#v", resource)
	}
}

func TestNormalizeRejectsMalformedOrUnknownInput(t *testing.T) {
	for _, test := range []struct{ provider, raw string }{
		{"aws", `{"ResourceTagMappingList":[{"ResourceARN":"not-an-arn"}]}`},
		{"azure", `[{"id":"","name":"demo","type":"x/y"}]`},
		{"gcp", `[{"name":"","assetType":"storage.googleapis.com/Bucket"}]`},
		{"gcp", `[{"name":"//storage.googleapis.com/projects/p/buckets/bad\nname","assetType":"storage.googleapis.com/Bucket"}]`},
		{"github", `{}`},
	} {
		if _, err := Normalize(test.provider, []byte(test.raw), "us-east-1"); err == nil {
			t.Fatalf("Normalize(%q) accepted invalid input", test.provider)
		}
	}
}

func TestNormalizeRejectsDuplicateAndOversizedInventory(t *testing.T) {
	duplicate := `[{"id":"/subscriptions/x/resourceGroups/demo","name":"demo","type":"Microsoft.Resources/resourceGroups"},{"id":"/subscriptions/x/resourceGroups/demo","name":"demo","type":"Microsoft.Resources/resourceGroups"}]`
	if _, err := Normalize("azure", []byte(duplicate), ""); err == nil {
		t.Fatal("duplicate external ID was accepted")
	}
	oversized := `[{"id":"/subscriptions/x/resourceGroups/demo","name":"` + strings.Repeat("x", 1025) + `","type":"Microsoft.Resources/resourceGroups"}]`
	if _, err := Normalize("azure", []byte(oversized), ""); err == nil {
		t.Fatal("oversized resource identity was accepted")
	}
}
