package marketplace

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestGenerateTerraformDocsNative(t *testing.T) {
	detail := ModuleDetail{
		ModuleSummary: ModuleSummary{
			Address:     "aws-ia/vpc/aws",
			Namespace:   "aws-ia",
			Name:        "vpc",
			Provider:    "aws",
			System:      "aws",
			Version:     "2.0.0",
			Description: "AWS VPC Module for pragmatic VPC deployment.",
		},
		Inputs: []ModuleInput{
			{Name: "vpc_cidr", Type: "string", Description: "CIDR block", Default: `"10.0.0.0/16"`, Required: false},
			{Name: "environment", Type: "string", Description: "Environment tag", Required: true},
		},
		Outputs: []ModuleOutput{
			{Name: "vpc_id", Description: "The ID of the VPC"},
		},
		Resources: []ModuleResource{
			{Name: "main", Type: "aws_vpc"},
		},
		ProviderDependencies: []ProviderDependency{
			{Name: "aws", Version: "~> 5.0"},
		},
	}

	doc := GenerateTerraformDocs(context.Background(), detail)

	if doc.Format != "terraform-docs/markdown-table" {
		t.Fatalf("unexpected format: %s", doc.Format)
	}

	md := doc.Markdown
	for _, want := range []string{
		"AWS VPC Module for pragmatic VPC deployment.",
		"## Requirements",
		"| <a name=\"requirement_aws\"></a> [aws](#requirement\\_aws) | ~> 5.0 |",
		"## Providers",
		"| <a name=\"provider_aws\"></a> [aws](#provider\\_aws) | ~> 5.0 |",
		"## Resources",
		"aws_vpc.main",
		"## Inputs",
		"| <a name=\"input_environment\"></a> [environment](#input\\_environment) | Environment tag | `string` | n/a | yes |",
		"| <a name=\"input_vpc\\_cidr\"></a> [vpc\\_cidr](#input\\_vpc\\_cidr) | CIDR block | `string` | \"10.0.0.0/16\" | no |",
		"## Outputs",
		"| <a name=\"output_vpc\\_id\"></a> [vpc\\_id](#output\\_vpc\\_id) | The ID of the VPC |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("expected markdown to contain %q, but got:\n%s", want, md)
		}
	}

	if len(doc.JSON) == 0 {
		t.Error("expected non-empty JSON documentation payload")
	}
}

func TestGenerateTerraformDocsWithLocalSource(t *testing.T) {
	dir := t.TempDir()
	mainTf := `
variable "cidr" {
  type        = string
  description = "VPC CIDR"
  default     = "10.0.0.0/16"
}
resource "aws_vpc" "this" {
  cidr_block = var.cidr
}
output "arn" {
  value       = aws_vpc.this.arn
  description = "VPC ARN"
}
`
	if err := osWriteFile(dir+"/main.tf", []byte(mainTf)); err != nil {
		t.Fatal(err)
	}

	detail := ModuleDetail{
		ModuleSummary: ModuleSummary{
			Address:   "local/vpc/aws",
			Namespace: "local",
			Name:      "vpc",
			Provider:  "aws",
			System:    "aws",
			Version:   "0.0.0-local",
		},
		LocalSource: dir,
	}

	doc := GenerateTerraformDocs(context.Background(), detail)
	if doc.Markdown == "" {
		t.Fatal("expected non-empty markdown output")
	}
	if !strings.Contains(doc.Markdown, "Inputs") || !strings.Contains(doc.Markdown, "cidr") {
		t.Errorf("expected markdown to contain Inputs and cidr, got:\n%s", doc.Markdown)
	}

	// Explicitly verify the native fallback parser used when terraform-docs CLI is absent (e.g. CI).
	nativeDoc := generateNativeTerraformDocs(detail)
	for _, want := range []string{"## Inputs", "cidr", "VPC CIDR", "## Resources", "aws_vpc.this", "## Outputs", "arn", "VPC ARN"} {
		if !strings.Contains(nativeDoc.Markdown, want) {
			t.Errorf("native doc missing %q:\n%s", want, nativeDoc.Markdown)
		}
	}
}

func osWriteFile(path string, data []byte) error {
	return os.WriteFile(path, data, 0644)
}
