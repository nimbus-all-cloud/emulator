package testgen

import (
	"context"
	"encoding/json"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func moduleFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	source := `variable "name" { type = string }
variable "enabled" {
  type = bool
  default = true
}
resource "aws_s3_bucket" "assets" { bucket = var.name }
output "bucket_name" { value = aws_s3_bucket.assets.bucket }
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestInspectAndGenerateReviewGatedPlanOnlyTerratest(t *testing.T) {
	schema, err := Inspect(moduleFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(schema.Variables) != 2 || !schema.Variables[1].Required || len(schema.Resources) != 1 || schema.Resources[0] != "aws_s3_bucket" || len(schema.Outputs) != 1 {
		t.Fatalf("schema = %+v", schema)
	}
	source, err := Generate(schema, []TestCase{BaselineCase(schema)}, "module_test", "..", false)
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	for _, expected := range []string{"REVIEW BEFORE RUNNING", "NIMBUS_RUN_GENERATED_TESTS", "terraform.InitAndPlan", "-backend=false", "-refresh=false", "TODO_REQUIRED"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("generated source missing %q:\n%s", expected, text)
		}
	}
	for _, forbidden := range []string{"terraform.Apply", "terraform.Destroy", "secret_key"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("generated source contains forbidden %q", forbidden)
		}
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "generated_test.go", source, parser.AllErrors); err != nil {
		t.Fatalf("generated source is not valid Go: %v", err)
	}
}

func TestInspectRejectsTerraformSourceSymlink(t *testing.T) {
	root := t.TempDir()
	moduleDir := filepath.Join(root, "module")
	if err := os.MkdirAll(moduleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.tf")
	if err := os.WriteFile(outside, []byte(`variable "secret_name" { type = string }`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(moduleDir, "main.tf")); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(moduleDir); err == nil || !strings.Contains(err.Error(), "regular files") {
		t.Fatalf("Terraform source symlink was accepted: %v", err)
	}
}

func TestAISuggestSendsSchemaOnlyAndValidatesResponse(t *testing.T) {
	schema, err := Inspect(moduleFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		encoded, _ := json.Marshal(request)
		if strings.Contains(string(encoded), "aws_s3_bucket.assets.bucket") || request["schema"] == nil {
			t.Fatalf("request leaked source or omitted schema: %s", encoded)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"format":"nimbus-terratest-suggestions-v1","cases":[{"name":"named bucket","description":"Plan one named bucket","variables":{"name":"nimbus-demo"}}]}`))
	}))
	defer server.Close()
	cases, err := Suggest(context.Background(), AIConfig{Endpoint: server.URL, Model: "local-test"}, schema)
	if err != nil || len(cases) != 1 || cases[0].Variables["name"] != "nimbus-demo" {
		t.Fatalf("cases = %+v, err=%v", cases, err)
	}
}
