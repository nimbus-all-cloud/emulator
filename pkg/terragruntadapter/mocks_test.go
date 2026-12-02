package terragruntadapter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAndRenderDeterministicMockContract(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mocks.json")
	raw := `{"format":"nimbus-terragrunt-mocks-v1","dependencies":[{"name":"vpc","config_path":"../vpc","force":true,"outputs":{"subnet_ids":["subnet-nimbus"],"vpc_id":"vpc-nimbus"}}]}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	contract, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	generated, err := Render(contract)
	if err != nil {
		t.Fatal(err)
	}
	text := string(generated)
	for _, expected := range []string{`dependency "vpc"`, `config_path = "../vpc"`, `skip_outputs = true`, `"subnet-nimbus"`, `mock_outputs_allowed_terraform_commands = ["validate", "plan"]`} {
		if !strings.Contains(text, expected) {
			t.Fatalf("generated HCL missing %q:\n%s", expected, text)
		}
	}
}

func TestRejectsUnsafeOrOversizedMockContracts(t *testing.T) {
	for _, contract := range []Contract{
		{Format: "wrong", Dependencies: []Dependency{{Name: "vpc", ConfigPath: "../vpc", Outputs: map[string]any{"id": "x"}}}},
		{Format: Format, Dependencies: []Dependency{{Name: "bad\nblock", ConfigPath: "../vpc", Outputs: map[string]any{"id": "x"}}}},
		{Format: Format, Dependencies: []Dependency{{Name: "vpc", ConfigPath: "../vpc\nmalicious", Outputs: map[string]any{"id": "x"}}}},
		{Format: Format, Dependencies: []Dependency{{Name: "vpc", ConfigPath: "../vpc", Outputs: map[string]any{}}}},
	} {
		if err := Validate(contract); err == nil {
			t.Fatalf("accepted invalid contract: %+v", contract)
		}
	}
}

func TestReferencesMockInclude(t *testing.T) {
	directory := t.TempDir()
	config := filepath.Join(directory, "terragrunt.hcl")
	if err := os.WriteFile(config, []byte(`include "nimbus_mocks" {
  path = get_env("NIMBUS_TERRAGRUNT_MOCKS_FILE")
  merge_strategy = "deep"
}`), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := ReferencesMockInclude(directory)
	if err != nil || !found {
		t.Fatalf("found=%t err=%v", found, err)
	}
	if err := os.WriteFile(config, []byte("inputs = {}"), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err = ReferencesMockInclude(directory)
	if err != nil || found {
		t.Fatalf("found=%t err=%v", found, err)
	}
	for _, commentOnly := range []string{
		`# include "nimbus_mocks" { path = get_env("NIMBUS_TERRAGRUNT_MOCKS_FILE") }`,
		`// NIMBUS_TERRAGRUNT_MOCKS_FILE`,
		`/* include "nimbus_mocks" {
  path = get_env("NIMBUS_TERRAGRUNT_MOCKS_FILE")
} */`,
		`inputs = { note = "NIMBUS_TERRAGRUNT_MOCKS_FILE" }`,
	} {
		if err := os.WriteFile(config, []byte(commentOnly), 0o600); err != nil {
			t.Fatal(err)
		}
		found, err = ReferencesMockInclude(directory)
		if err != nil || found {
			t.Fatalf("comment/string-only reference accepted: %q (found=%t err=%v)", commentOnly, found, err)
		}
	}
}
