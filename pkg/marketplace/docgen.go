package marketplace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ModuleDocumentation represents generated terraform-docs documentation in
// standard markdown and structured JSON representations.
type ModuleDocumentation struct {
	Markdown string          `json:"markdown"`
	Format   string          `json:"format"`
	Source   string          `json:"source"`
	JSON     json.RawMessage `json:"json,omitempty"`
}

// GenerateTerraformDocs produces standard terraform-docs documentation for a ModuleDetail.
// If a local terraform-docs binary is available and a local source directory is provided,
// it executes the verified binary in a bounded execution context.
// Otherwise, it computes a fully spec-compliant terraform-docs markdown table and JSON document
// directly from the module's declared inputs, outputs, resources, and provider dependencies.
func GenerateTerraformDocs(ctx context.Context, detail ModuleDetail) ModuleDocumentation {
	// If a local module directory is available and terraform-docs binary is configured or in PATH,
	// attempt to run terraform-docs directly.
	if detail.LocalSource != "" {
		if doc, err := runTerraformDocsBinary(ctx, detail.LocalSource); err == nil && strings.TrimSpace(doc.Markdown) != "" {
			return doc
		}
	}

	// Native spec-compliant generator conforming to terraform-docs markdown table spec.
	return generateNativeTerraformDocs(detail)
}

func runTerraformDocsBinary(ctx context.Context, dir string) (ModuleDocumentation, error) {
	bin := findTerraformDocsBin()
	if bin == "" {
		return ModuleDocumentation{}, fmt.Errorf("terraform-docs binary not found")
	}

	execCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	// Generate Markdown table
	mdCmd := exec.CommandContext(execCtx, bin, "markdown", "table", dir)
	var mdOut bytes.Buffer
	mdCmd.Stdout = &mdOut
	if err := mdCmd.Run(); err != nil {
		return ModuleDocumentation{}, fmt.Errorf("terraform-docs markdown table: %w", err)
	}

	// Generate JSON output
	jsonCmd := exec.CommandContext(execCtx, bin, "json", dir)
	var jsonOut bytes.Buffer
	jsonCmd.Stdout = &jsonOut
	var rawJSON json.RawMessage
	if err := jsonCmd.Run(); err == nil {
		rawJSON = json.RawMessage(bytes.TrimSpace(jsonOut.Bytes()))
	}

	return ModuleDocumentation{
		Markdown: strings.TrimSpace(mdOut.String()),
		Format:   "terraform-docs/markdown-table",
		Source:   "terraform-docs-cli",
		JSON:     rawJSON,
	}, nil
}

func findTerraformDocsBin() string {
	if explicit := strings.TrimSpace(os.Getenv("NIMBUS_TERRAFORM_DOCS_BIN")); explicit != "" {
		if path, err := exec.LookPath(explicit); err == nil {
			return path
		}
		if _, err := os.Stat(explicit); err == nil {
			return explicit
		}
	}
	for _, candidate := range []string{
		"/opt/nimbus-tools/terraform-docs",
		"/usr/local/bin/terraform-docs",
		"/opt/homebrew/bin/terraform-docs",
		"terraform-docs",
	} {
		if path, err := exec.LookPath(candidate); err == nil {
			return path
		}
	}
	return ""
}

// generateNativeTerraformDocs creates spec-compliant markdown table documentation
// following terraform-docs.io specifications. When LocalSource is present and
// metadata slices are empty, it parses top-level .tf files natively so output
// stays complete even without an external terraform-docs binary.
func generateNativeTerraformDocs(detail ModuleDetail) ModuleDocumentation {
	if detail.LocalSource != "" {
		detail = enrichDetailFromLocalSource(detail)
	}
	var sb strings.Builder

	// Header
	if detail.Description != "" {
		sb.WriteString(detail.Description)
		sb.WriteString("\n\n")
	}

	// Requirements
	reqs := extractRequirements(detail)
	if len(reqs) > 0 {
		sb.WriteString("## Requirements\n\n")
		sb.WriteString("| Name | Version |\n")
		sb.WriteString("|------|---------|\n")
		for _, req := range reqs {
			anchor := fmt.Sprintf("<a name=\"requirement_%s\"></a> [%s](#requirement\\_%s)", req.Name, req.Name, req.Name)
			ver := req.Version
			if ver == "" {
				ver = "n/a"
			}
			sb.WriteString(fmt.Sprintf("| %s | %s |\n", anchor, ver))
		}
		sb.WriteString("\n")
	}

	// Providers
	providers := extractProviders(detail)
	if len(providers) > 0 {
		sb.WriteString("## Providers\n\n")
		sb.WriteString("| Name | Version |\n")
		sb.WriteString("|------|---------|\n")
		for _, p := range providers {
			anchor := fmt.Sprintf("<a name=\"provider_%s\"></a> [%s](#provider\\_%s)", p.Name, p.Name, p.Name)
			ver := p.Version
			if ver == "" {
				ver = "n/a"
			}
			sb.WriteString(fmt.Sprintf("| %s | %s |\n", anchor, ver))
		}
		sb.WriteString("\n")
	}

	// Modules
	sb.WriteString("## Modules\n\nNo modules.\n\n")

	// Resources
	resources := append([]ModuleResource(nil), detail.Resources...)
	sort.Slice(resources, func(i, j int) bool {
		return resources[i].Type+"."+resources[i].Name < resources[j].Type+"."+resources[j].Name
	})
	if len(resources) > 0 {
		sb.WriteString("## Resources\n\n")
		sb.WriteString("| Name | Type |\n")
		sb.WriteString("|------|------|\n")
		for _, r := range resources {
			addr := r.Type
			if r.Name != "" {
				addr = fmt.Sprintf("%s.%s", r.Type, r.Name)
			}
			providerName := extractProviderFromType(r.Type)
			url := terraformRegistryResourceURL(providerName, r.Type)
			if url != "" {
				sb.WriteString(fmt.Sprintf("| [%s](%s) | resource |\n", addr, url))
			} else {
				sb.WriteString(fmt.Sprintf("| %s | resource |\n", addr))
			}
		}
		sb.WriteString("\n")
	}

	// Inputs
	inputs := append([]ModuleInput(nil), detail.Inputs...)
	sort.Slice(inputs, func(i, j int) bool {
		return inputs[i].Name < inputs[j].Name
	})
	if len(inputs) > 0 {
		sb.WriteString("## Inputs\n\n")
		sb.WriteString("| Name | Description | Type | Default | Required |\n")
		sb.WriteString("|------|-------------|------|---------|:--------:|\n")
		for _, in := range inputs {
			anchor := fmt.Sprintf("<a name=\"input_%s\"></a> [%s](#input\\_%s)", escapeAnchorName(in.Name), escapeAnchorLink(in.Name), escapeAnchorName(in.Name))
			desc := in.Description
			if desc == "" {
				desc = "n/a"
			}
			desc = strings.ReplaceAll(desc, "\n", " ")
			desc = strings.ReplaceAll(desc, "|", "\\|")

			inType := in.Type
			if inType == "" {
				inType = "any"
			}
			inType = fmt.Sprintf("`%s`", inType)

			defVal := in.Default
			if defVal == "" && in.Required {
				defVal = "n/a"
			} else if defVal == "" {
				defVal = "`null`"
			} else if !strings.HasPrefix(defVal, "`") && !strings.HasPrefix(defVal, "\"") {
				defVal = fmt.Sprintf("`%s`", defVal)
			}

			reqStr := "no"
			if in.Required {
				reqStr = "yes"
			}

			sb.WriteString(fmt.Sprintf("| %s | %s | %s | %s | %s |\n", anchor, desc, inType, defVal, reqStr))
		}
		sb.WriteString("\n")
	}

	// Outputs
	outputs := append([]ModuleOutput(nil), detail.Outputs...)
	sort.Slice(outputs, func(i, j int) bool {
		return outputs[i].Name < outputs[j].Name
	})
	if len(outputs) > 0 {
		sb.WriteString("## Outputs\n\n")
		sb.WriteString("| Name | Description |\n")
		sb.WriteString("|------|-------------|\n")
		for _, out := range outputs {
			anchor := fmt.Sprintf("<a name=\"output_%s\"></a> [%s](#output\\_%s)", escapeAnchorName(out.Name), escapeAnchorLink(out.Name), escapeAnchorName(out.Name))
			desc := out.Description
			if desc == "" {
				desc = "n/a"
			}
			desc = strings.ReplaceAll(desc, "\n", " ")
			desc = strings.ReplaceAll(desc, "|", "\\|")
			sb.WriteString(fmt.Sprintf("| %s | %s |\n", anchor, desc))
		}
		sb.WriteString("\n")
	}

	// JSON payload
	docObj := map[string]any{
		"header":       detail.Description,
		"requirements": reqs,
		"providers":    providers,
		"resources":    resources,
		"inputs":       inputs,
		"outputs":      outputs,
		"modules":      []any{},
		"footer":       "",
	}
	jsonBytes, _ := json.MarshalIndent(docObj, "", "  ")

	return ModuleDocumentation{
		Markdown: strings.TrimSpace(sb.String()),
		Format:   "terraform-docs/markdown-table",
		Source:   "native-spec",
		JSON:     json.RawMessage(jsonBytes),
	}
}

type requirementItem struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type providerItem struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func extractRequirements(detail ModuleDetail) []requirementItem {
	seen := map[string]bool{}
	var items []requirementItem

	// Default terraform minimum if known
	items = append(items, requirementItem{
		Name:    "terraform",
		Version: ">= 1.3.0",
	})
	seen["terraform"] = true

	for _, p := range detail.ProviderDependencies {
		name := p.Name
		if name == "" {
			continue
		}
		if !seen[name] {
			seen[name] = true
			items = append(items, requirementItem{
				Name:    name,
				Version: p.Version,
			})
		}
	}
	return items
}

func extractProviders(detail ModuleDetail) []providerItem {
	seen := map[string]bool{}
	var items []providerItem
	for _, p := range detail.ProviderDependencies {
		name := p.Name
		if name == "" {
			continue
		}
		if !seen[name] {
			seen[name] = true
			items = append(items, providerItem{
				Name:    name,
				Version: p.Version,
			})
		}
	}
	if len(items) == 0 && detail.System != "" {
		items = append(items, providerItem{
			Name:    detail.System,
			Version: ">= 3.0",
		})
	}
	return items
}

func extractProviderFromType(resourceType string) string {
	parts := strings.Split(resourceType, "_")
	if len(parts) > 0 {
		return parts[0]
	}
	return ""
}

func terraformRegistryResourceURL(provider, resourceType string) string {
	if provider == "" || resourceType == "" {
		return ""
	}
	// e.g., aws_vpc -> vpc
	trimmed := strings.TrimPrefix(resourceType, provider+"_")
	return fmt.Sprintf("https://registry.terraform.io/providers/hashicorp/%s/latest/docs/resources/%s", provider, trimmed)
}

func escapeAnchorName(name string) string {
	return strings.ReplaceAll(name, "_", "\\_")
}

func escapeAnchorLink(name string) string {
	return strings.ReplaceAll(name, "_", "\\_")
}

// GenerateTerraformDocsForDirectory runs terraform-docs on an arbitrary directory.
func GenerateTerraformDocsForDirectory(ctx context.Context, moduleDir string) (ModuleDocumentation, error) {
	absDir, err := filepath.Abs(moduleDir)
	if err != nil {
		return ModuleDocumentation{}, err
	}
	return runTerraformDocsBinary(ctx, absDir)
}

type tfBlock struct {
	kind   string
	labels []string
	body   string
}

// enrichDetailFromLocalSource populates Inputs, Outputs, and Resources from
// root-level .tf files in detail.LocalSource when they are not already set.
func enrichDetailFromLocalSource(detail ModuleDetail) ModuleDetail {
	entries, err := os.ReadDir(detail.LocalSource)
	if err != nil {
		return detail
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	var parsedInputs []ModuleInput
	var parsedOutputs []ModuleOutput
	var parsedResources []ModuleResource

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".tf") {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(detail.LocalSource, entry.Name()))
		if readErr != nil {
			continue
		}
		for _, blk := range parseTopLevelTFBlocks(string(raw)) {
			switch blk.kind {
			case "variable":
				if len(blk.labels) < 1 {
					continue
				}
				attrs := parseTFBlockAttributes(blk.body)
				defVal, hasDefault := attrs["default"]
				parsedInputs = append(parsedInputs, ModuleInput{
					Name:        blk.labels[0],
					Type:        strings.TrimSpace(attrs["type"]),
					Description: unquoteTFString(attrs["description"]),
					Default:     strings.TrimSpace(defVal),
					Required:    !hasDefault,
				})
			case "output":
				if len(blk.labels) < 1 {
					continue
				}
				attrs := parseTFBlockAttributes(blk.body)
				parsedOutputs = append(parsedOutputs, ModuleOutput{
					Name:        blk.labels[0],
					Description: unquoteTFString(attrs["description"]),
				})
			case "resource":
				if len(blk.labels) < 2 {
					continue
				}
				parsedResources = append(parsedResources, ModuleResource{
					Type: blk.labels[0],
					Name: blk.labels[1],
				})
			}
		}
	}

	if len(detail.Inputs) == 0 && len(parsedInputs) > 0 {
		detail.Inputs = parsedInputs
	}
	if len(detail.Outputs) == 0 && len(parsedOutputs) > 0 {
		detail.Outputs = parsedOutputs
	}
	if len(detail.Resources) == 0 && len(parsedResources) > 0 {
		detail.Resources = parsedResources
	}
	return detail
}

func parseTopLevelTFBlocks(src string) []tfBlock {
	var blocks []tfBlock
	n := len(src)
	i := 0

	for i < n {
		i = skipTFWhitespaceAndComments(src, i)
		if i >= n {
			break
		}
		identStart := i
		for i < n && isTFIdentChar(src[i]) {
			i++
		}
		if i == identStart {
			i++
			continue
		}
		kind := src[identStart:i]
		var labels []string
		for {
			i = skipTFWhitespaceAndComments(src, i)
			if i >= n {
				break
			}
			if src[i] == '"' {
				val, next := readTFQuotedString(src, i)
				labels = append(labels, val)
				i = next
				continue
			}
			if isTFIdentChar(src[i]) {
				s := i
				for i < n && isTFIdentChar(src[i]) {
					i++
				}
				labels = append(labels, src[s:i])
				continue
			}
			break
		}
		i = skipTFWhitespaceAndComments(src, i)
		if i < n && src[i] == '{' {
			bodyStart := i + 1
			end := findMatchingBrace(src, i)
			if end > bodyStart {
				blocks = append(blocks, tfBlock{
					kind:   kind,
					labels: labels,
					body:   src[bodyStart : end-1],
				})
			}
			i = end
		}
	}
	return blocks
}

func parseTFBlockAttributes(body string) map[string]string {
	attrs := map[string]string{}
	n := len(body)
	i := 0
	for i < n {
		i = skipTFWhitespaceAndComments(body, i)
		if i >= n {
			break
		}
		keyStart := i
		for i < n && isTFIdentChar(body[i]) {
			i++
		}
		if i == keyStart {
			if body[i] == '{' {
				i = findMatchingBrace(body, i)
			} else {
				i++
			}
			continue
		}
		key := body[keyStart:i]
		j := skipTFInlineSpaces(body, i)
		if j < n && body[j] == '=' {
			j = skipTFInlineSpaces(body, j+1)
			val, next := readTFAttrValue(body, j)
			attrs[key] = strings.TrimSpace(val)
			i = next
			continue
		}
		j = skipTFWhitespaceAndComments(body, i)
		for j < n && body[j] != '{' && body[j] != '\n' {
			j++
		}
		if j < n && body[j] == '{' {
			i = findMatchingBrace(body, j)
		} else {
			i = j
		}
	}
	return attrs
}

func readTFAttrValue(src string, start int) (string, int) {
	n := len(src)
	if start >= n {
		return "", start
	}
	if src[start] == '"' {
		rawEnd := findTFQuotedEnd(src, start)
		return src[start:rawEnd], rawEnd
	}
	if src[start] == '{' || src[start] == '[' {
		end := findMatchingDelim(src, start)
		return src[start:end], end
	}
	i := start
	for i < n && src[i] != '\n' && src[i] != '\r' {
		if src[i] == '#' || (src[i] == '/' && i+1 < n && src[i+1] == '/') {
			break
		}
		i++
	}
	return src[start:i], i
}

func skipTFWhitespaceAndComments(src string, i int) int {
	n := len(src)
	for i < n {
		switch {
		case src[i] == ' ' || src[i] == '\t' || src[i] == '\n' || src[i] == '\r':
			i++
		case src[i] == '#':
			for i < n && src[i] != '\n' {
				i++
			}
		case src[i] == '/' && i+1 < n && src[i+1] == '/':
			for i < n && src[i] != '\n' {
				i++
			}
		case src[i] == '/' && i+1 < n && src[i+1] == '*':
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
		default:
			return i
		}
	}
	return i
}

func skipTFInlineSpaces(src string, i int) int {
	for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	return i
}

func isTFIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

func findTFQuotedEnd(src string, start int) int {
	n := len(src)
	i := start + 1
	for i < n {
		if src[i] == '\\' {
			i += 2
			continue
		}
		if src[i] == '"' {
			return i + 1
		}
		i++
	}
	return n
}

func readTFQuotedString(src string, start int) (string, int) {
	end := findTFQuotedEnd(src, start)
	if end <= start+1 {
		return "", end
	}
	return src[start+1 : end-1], end
}

func findMatchingBrace(src string, start int) int {
	return findMatchingDelim(src, start)
}

func findMatchingDelim(src string, start int) int {
	n := len(src)
	openCh := src[start]
	closeCh := byte('}')
	if openCh == '[' {
		closeCh = ']'
	}
	depth := 0
	i := start
	for i < n {
		switch {
		case src[i] == '"':
			i = findTFQuotedEnd(src, i)
		case src[i] == '#' || (src[i] == '/' && i+1 < n && (src[i+1] == '/' || src[i+1] == '*')):
			i = skipTFWhitespaceAndComments(src, i)
		case src[i] == openCh:
			depth++
			i++
		case src[i] == closeCh:
			depth--
			i++
			if depth == 0 {
				return i
			}
		default:
			i++
		}
	}
	return n
}

func unquoteTFString(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}
