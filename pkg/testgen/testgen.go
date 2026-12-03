// Package testgen inspects Terraform module structure and creates reviewable,
// plan-only Terratest source. Optional AI receives only the extracted schema,
// never Terraform source, state, credentials, or variable values.
package testgen

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const SchemaFormat = "nimbus-terraform-module-schema-v1"

type Variable struct {
	Name     string `json:"name"`
	Type     string `json:"type,omitempty"`
	Required bool   `json:"required"`
}

type Schema struct {
	Format    string     `json:"format"`
	Name      string     `json:"name"`
	Variables []Variable `json:"variables"`
	Resources []string   `json:"resources"`
	Outputs   []string   `json:"outputs"`
}

type TestCase struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Variables   map[string]any `json:"variables"`
}

var (
	variableStart = regexp.MustCompile(`(?m)^\s*variable\s+"([A-Za-z_][A-Za-z0-9_-]*)"\s*\{`)
	resourceBlock = regexp.MustCompile(`(?m)^\s*resource\s+"([A-Za-z0-9_-]+)"\s+"[A-Za-z_][A-Za-z0-9_-]*"\s*\{`)
	outputBlock   = regexp.MustCompile(`(?m)^\s*output\s+"([A-Za-z_][A-Za-z0-9_-]*)"\s*\{`)
	typeLine      = regexp.MustCompile(`(?m)^\s*type\s*=\s*([^\n#]+)`)
	defaultLine   = regexp.MustCompile(`(?m)^\s*default\s*=`)
)

func Inspect(moduleDir string) (Schema, error) {
	moduleDir, err := filepath.Abs(moduleDir)
	if err != nil {
		return Schema{}, err
	}
	moduleDir, err = filepath.EvalSymlinks(moduleDir)
	if err != nil {
		return Schema{}, errors.New("Terraform module directory is not readable")
	}
	info, err := os.Stat(moduleDir)
	if err != nil || !info.IsDir() {
		return Schema{}, errors.New("Terraform module directory is not readable")
	}
	files := []string{}
	err = filepath.WalkDir(moduleDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if entry.Name() == ".terraform" || entry.Name() == ".git" || entry.Name() == ".terragrunt-cache" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(entry.Name(), ".tf") {
			info, err := entry.Info()
			if err != nil || !info.Mode().IsRegular() {
				return errors.New("Terraform source files must be regular files inside the module directory")
			}
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return Schema{}, err
	}
	if len(files) == 0 || len(files) > 200 {
		return Schema{}, errors.New("module must contain 1-200 Terraform .tf files")
	}
	sort.Strings(files)
	schema := Schema{Format: SchemaFormat, Name: filepath.Base(moduleDir), Variables: []Variable{}, Resources: []string{}, Outputs: []string{}}
	seenVariables, seenResources, seenOutputs := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var total int64
	for _, path := range files {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() < 0 || total+info.Size() > 5<<20 {
			return Schema{}, errors.New("Terraform source exceeds the 5 MiB inspection limit")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return Schema{}, err
		}
		total += int64(len(raw))
		for _, match := range variableStart.FindAllSubmatchIndex(raw, -1) {
			name := string(raw[match[2]:match[3]])
			if seenVariables[name] {
				continue
			}
			seenVariables[name] = true
			block := terraformBlock(raw, match[1]-1)
			typeName := "any"
			if found := typeLine.FindSubmatch(block); len(found) == 2 {
				typeName = strings.TrimSpace(string(found[1]))
				if len(typeName) > 256 {
					typeName = "complex"
				}
			}
			schema.Variables = append(schema.Variables, Variable{Name: name, Type: typeName, Required: !defaultLine.Match(block)})
		}
		for _, match := range resourceBlock.FindAllSubmatch(raw, -1) {
			name := string(match[1])
			if !seenResources[name] {
				seenResources[name] = true
				schema.Resources = append(schema.Resources, name)
			}
		}
		for _, match := range outputBlock.FindAllSubmatch(raw, -1) {
			name := string(match[1])
			if !seenOutputs[name] {
				seenOutputs[name] = true
				schema.Outputs = append(schema.Outputs, name)
			}
		}
	}
	sort.Slice(schema.Variables, func(i, j int) bool { return schema.Variables[i].Name < schema.Variables[j].Name })
	sort.Strings(schema.Resources)
	sort.Strings(schema.Outputs)
	return schema, nil
}

func terraformBlock(raw []byte, openingBrace int) []byte {
	if openingBrace < 0 || openingBrace >= len(raw) || raw[openingBrace] != '{' {
		return nil
	}
	depth := 0
	inString, escaped, lineComment, blockComment := false, false, false, false
	for index := openingBrace; index < len(raw); index++ {
		char := raw[index]
		var next byte
		if index+1 < len(raw) {
			next = raw[index+1]
		}
		switch {
		case lineComment:
			if char == '\n' {
				lineComment = false
			}
		case blockComment:
			if char == '*' && next == '/' {
				blockComment = false
				index++
			}
		case inString:
			if escaped {
				escaped = false
			} else if char == '\\' {
				escaped = true
			} else if char == '"' {
				inString = false
			}
		case char == '#':
			lineComment = true
		case char == '/' && next == '/':
			lineComment = true
			index++
		case char == '/' && next == '*':
			blockComment = true
			index++
		case char == '"':
			inString = true
		case char == '{':
			depth++
		case char == '}':
			depth--
			if depth == 0 {
				return raw[openingBrace : index+1]
			}
		}
	}
	return raw[openingBrace:]
}

func BaselineCase(schema Schema) TestCase {
	variables := map[string]any{}
	for _, variable := range schema.Variables {
		if variable.Required {
			variables[variable.Name] = placeholder(variable.Type)
		}
	}
	return TestCase{Name: "baseline", Description: "Plan the module with review-required placeholders for every required input.", Variables: variables}
}

func placeholder(typeName string) any {
	typeName = strings.TrimSpace(typeName)
	switch {
	case typeName == "bool":
		return false
	case typeName == "number":
		return float64(0)
	case strings.HasPrefix(typeName, "list("), strings.HasPrefix(typeName, "set("), strings.HasPrefix(typeName, "tuple("):
		return []any{}
	case strings.HasPrefix(typeName, "map("), strings.HasPrefix(typeName, "object("):
		return map[string]any{}
	default:
		return "TODO_REQUIRED"
	}
}

func ValidateCases(schema Schema, cases []TestCase) ([]TestCase, error) {
	if len(cases) == 0 || len(cases) > 20 {
		return nil, errors.New("test plan must contain 1-20 cases")
	}
	known := map[string]Variable{}
	for _, variable := range schema.Variables {
		known[variable.Name] = variable
	}
	seen := map[string]bool{}
	clean := make([]TestCase, 0, len(cases))
	for index, testCase := range cases {
		testCase.Name = strings.TrimSpace(testCase.Name)
		if !safeTestName(testCase.Name) || seen[testCase.Name] {
			return nil, fmt.Errorf("cases[%d].name is invalid or duplicated", index)
		}
		seen[testCase.Name] = true
		if len(testCase.Description) > 500 || strings.ContainsAny(testCase.Description, "\x00\r") {
			return nil, fmt.Errorf("cases[%d].description is invalid", index)
		}
		if testCase.Variables == nil {
			testCase.Variables = map[string]any{}
		}
		for name := range testCase.Variables {
			if _, exists := known[name]; !exists {
				return nil, fmt.Errorf("cases[%d] contains unknown variable %q", index, name)
			}
		}
		for _, variable := range schema.Variables {
			if _, exists := testCase.Variables[variable.Name]; variable.Required && !exists {
				testCase.Variables[variable.Name] = placeholder(variable.Type)
			}
		}
		clean = append(clean, testCase)
	}
	return clean, nil
}

func safeTestName(name string) bool {
	if name == "" || len(name) > 80 {
		return false
	}
	for _, char := range name {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-' || char == '_' || char == ' ' {
			continue
		}
		return false
	}
	return true
}

func Generate(schema Schema, cases []TestCase, packageName, terraformDir string, aiGenerated bool) ([]byte, error) {
	if !regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`).MatchString(packageName) {
		return nil, errors.New("package name is not a valid Go identifier")
	}
	validated, err := ValidateCases(schema, cases)
	if err != nil {
		return nil, err
	}
	type generatedCase struct {
		Name, Description, JSON string
	}
	generated := make([]generatedCase, 0, len(validated))
	for _, testCase := range validated {
		encoded, err := json.Marshal(testCase.Variables)
		if err != nil {
			return nil, fmt.Errorf("encode case %q: %w", testCase.Name, err)
		}
		generated = append(generated, generatedCase{Name: testCase.Name, Description: testCase.Description, JSON: string(encoded)})
	}
	var source strings.Builder
	source.WriteString("// Code generated by Nimbus; REVIEW BEFORE RUNNING.\n")
	if aiGenerated {
		source.WriteString("// Test-case suggestions were produced by an operator-configured AI endpoint from schema-only metadata.\n")
	}
	source.WriteString("// Nimbus never executes this file automatically and this test never applies or destroys infrastructure.\n")
	source.WriteString("package " + packageName + "\n\n")
	source.WriteString("import (\n\t\"encoding/json\"\n\t\"os\"\n\t\"testing\"\n\n\t\"github.com/gruntwork-io/terratest/modules/terraform\"\n)\n\n")
	source.WriteString("func TestNimbusGeneratedModulePlan(t *testing.T) {\n")
	source.WriteString("\tif os.Getenv(\"NIMBUS_RUN_GENERATED_TESTS\") != \"1\" { t.Skip(\"review placeholders, then set NIMBUS_RUN_GENERATED_TESTS=1\") }\n")
	source.WriteString("\tif os.Getenv(\"NIMBUS_ENDPOINT\") == \"\" { t.Fatal(\"set NIMBUS_ENDPOINT to a running emulator before executing go test ./...\") }\n")
	source.WriteString("\ttestCases := []struct { name, description, variablesJSON string }{\n")
	for _, testCase := range generated {
		source.WriteString("\t\t{" + strconv.Quote(testCase.Name) + ", " + strconv.Quote(testCase.Description) + ", " + strconv.Quote(testCase.JSON) + "},\n")
	}
	source.WriteString("\t}\n")
	source.WriteString("\tfor _, testCase := range testCases {\n\t\tt.Run(testCase.name, func(t *testing.T) {\n")
	source.WriteString("\t\t\tif testCase.description != \"\" { t.Log(testCase.description) }\n")
	source.WriteString("\t\t\tvar variables map[string]interface{}\n\t\t\tif err := json.Unmarshal([]byte(testCase.variablesJSON), &variables); err != nil { t.Fatal(err) }\n")
	source.WriteString("\t\t\tfor name, value := range variables { if value == \"TODO_REQUIRED\" { t.Fatalf(\"replace review placeholder for variable %s\", name) } }\n")
	source.WriteString("\t\t\toptions := terraform.WithDefaultRetryableErrors(t, &terraform.Options{\n")
	source.WriteString("\t\t\t\tTerraformDir: " + strconv.Quote(filepath.ToSlash(terraformDir)) + ", TerraformBinary: nimbusTerraformBinary(), Vars: variables, NoColor: true,\n")
	source.WriteString("\t\t\t\tEnvVars: nimbusProviderEnvironment(),\n")
	source.WriteString("\t\t\t\tExtraArgs: terraform.ExtraArgs{Init: []string{\"-backend=false\"}, Plan: []string{\"-refresh=false\", \"-lock=false\"}},\n")
	source.WriteString("\t\t\t})\n\t\t\tterraform.InitAndPlan(t, options)\n\t\t})\n\t}\n}\n\n")
	source.WriteString("func nimbusTerraformBinary() string { if value := os.Getenv(\"NIMBUS_TERRAFORM_BINARY\"); value != \"\" { return value }; return \"tofu\" }\n\n")
	source.WriteString("func nimbusProviderEnvironment() map[string]string {\n\tnames := []string{\"NIMBUS_ENDPOINT\", \"AWS_ENDPOINT_URL\", \"AWS_REGION\", \"AWS_ACCESS_KEY_ID\", \"AWS_SECRET_ACCESS_KEY\", \"AZURE_ENDPOINT\", \"ARM_ENDPOINT\", \"GCP_ENDPOINT\", \"GOOGLE_PROJECT\", \"GOOGLE_OAUTH_ACCESS_TOKEN\", \"NIMBUS_SESSION_ID\"}\n\tenvironment := map[string]string{}\n\tfor _, name := range names { if value := os.Getenv(name); value != \"\" { environment[name] = value } }\n\treturn environment\n}\n")
	formatted, err := format.Source([]byte(source.String()))
	if err != nil {
		return nil, fmt.Errorf("format generated Terratest: %w\n%s", err, source.String())
	}
	return bytes.Clone(formatted), nil
}
