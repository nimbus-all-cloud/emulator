package terraform

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// PlanGraphNode represents a resource node in the plan topology.
type PlanGraphNode struct {
	ID        string         `json:"id"`
	Address   string         `json:"address"`
	Module    string         `json:"module,omitempty"`
	Mode      string         `json:"mode"`
	Type      string         `json:"type"`
	Name      string         `json:"name"`
	Provider  string         `json:"provider"`
	Service   string         `json:"service"`
	Action    string         `json:"action"`
	Actions   []string       `json:"actions"`
	Values    map[string]any `json:"values,omitempty"`
	Supported bool           `json:"supported"`
}

// PlanGraphEdge represents a dependency or reference connection between nodes.
type PlanGraphEdge struct {
	ID   string `json:"id"`
	From string `json:"from"`
	To   string `json:"to"`
	Type string `json:"type"`
}

// PlanGraph represents the full topology graph derived from a Terraform plan.
type PlanGraph struct {
	Nodes   []PlanGraphNode  `json:"nodes"`
	Edges   []PlanGraphEdge  `json:"edges"`
	Summary PlanGraphSummary `json:"summary"`
}

// PlanGraphSummary provides high-level count metrics for the plan graph.
type PlanGraphSummary struct {
	Total  int `json:"total"`
	Create int `json:"create"`
	Update int `json:"update"`
	Delete int `json:"delete"`
	NoOp   int `json:"no_op"`
	Read   int `json:"read"`
	Edges  int `json:"edges"`
}

type rawPlanDoc struct {
	FormatVersion string `json:"format_version,omitempty"`
	TerraformVer  string `json:"terraform_version,omitempty"`
	PlannedValues struct {
		RootModule *rawPlanModuleNode `json:"root_module"`
	} `json:"planned_values"`
	ResourceChanges []rawResourceChange `json:"resource_changes"`
	Configuration   struct {
		RootModule *rawConfigModule `json:"root_module"`
	} `json:"configuration"`
}

type rawPlanModuleNode struct {
	Address      string              `json:"address,omitempty"`
	Resources    []rawPlanResource   `json:"resources"`
	ChildModules []rawPlanModuleNode `json:"child_modules"`
}

type rawPlanResource struct {
	Address string         `json:"address"`
	Mode    string         `json:"mode"`
	Type    string         `json:"type"`
	Name    string         `json:"name"`
	Values  map[string]any `json:"values"`
}

type rawResourceChange struct {
	Address string `json:"address"`
	Module  string `json:"module_address,omitempty"`
	Mode    string `json:"mode"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Change  struct {
		Actions []string       `json:"actions"`
		Before  map[string]any `json:"before"`
		After   map[string]any `json:"after"`
	} `json:"change"`
}

type rawConfigModule struct {
	Resources    []rawConfigResource `json:"resources"`
	ChildModules []rawConfigModule   `json:"child_modules"`
}

type rawConfigResource struct {
	Address     string         `json:"address"`
	Mode        string         `json:"mode"`
	Type        string         `json:"type"`
	Name        string         `json:"name"`
	Expressions map[string]any `json:"expressions"`
}

// ParsePlanGraph extracts resources, planned actions, values, and inter-resource
// connections from a Terraform plan output (JSON format).
func ParsePlanGraph(data []byte) (*PlanGraph, error) {
	var plan rawPlanDoc
	if err := json.Unmarshal(data, &plan); err != nil {
		return nil, fmt.Errorf("terraform: invalid plan JSON: %w", err)
	}

	nodeMap := make(map[string]*PlanGraphNode)

	// 1. Traverse planned_values
	var walkPlanned func(m *rawPlanModuleNode, modAddr string)
	walkPlanned = func(m *rawPlanModuleNode, modAddr string) {
		if m == nil {
			return
		}
		curMod := modAddr
		if m.Address != "" {
			curMod = m.Address
		}
		for _, r := range m.Resources {
			if r.Address == "" {
				r.Address = r.Type + "." + r.Name
				if curMod != "" {
					r.Address = curMod + "." + r.Address
				}
			}
			provider, service := classifyResourceType(r.Type)
			nodeMap[r.Address] = &PlanGraphNode{
				ID:        r.Address,
				Address:   r.Address,
				Module:    curMod,
				Mode:      r.Mode,
				Type:      r.Type,
				Name:      r.Name,
				Provider:  provider,
				Service:   service,
				Action:    "create",
				Actions:   []string{"create"},
				Values:    r.Values,
				Supported: isTypeSupported(provider, service, r.Type),
			}
		}
		for i := range m.ChildModules {
			walkPlanned(&m.ChildModules[i], curMod)
		}
	}
	walkPlanned(plan.PlannedValues.RootModule, "")

	// 2. Overlay resource_changes for actions & diffs
	summary := PlanGraphSummary{}
	for _, rc := range plan.ResourceChanges {
		addr := rc.Address
		if addr == "" {
			addr = rc.Type + "." + rc.Name
			if rc.Module != "" {
				addr = rc.Module + "." + addr
			}
		}
		primaryAction := "no-op"
		if len(rc.Change.Actions) > 0 {
			primaryAction = rc.Change.Actions[0]
			if len(rc.Change.Actions) == 2 && rc.Change.Actions[0] == "delete" && rc.Change.Actions[1] == "create" {
				primaryAction = "replace"
			}
		}

		switch primaryAction {
		case "create":
			summary.Create++
		case "update", "replace":
			summary.Update++
		case "delete":
			summary.Delete++
		case "read":
			summary.Read++
		default:
			summary.NoOp++
		}

		node, exists := nodeMap[addr]
		if !exists {
			provider, service := classifyResourceType(rc.Type)
			vals := rc.Change.After
			if vals == nil {
				vals = rc.Change.Before
			}
			node = &PlanGraphNode{
				ID:        addr,
				Address:   addr,
				Module:    rc.Module,
				Mode:      rc.Mode,
				Type:      rc.Type,
				Name:      rc.Name,
				Provider:  provider,
				Service:   service,
				Values:    vals,
				Supported: isTypeSupported(provider, service, rc.Type),
			}
			nodeMap[addr] = node
		}
		node.Action = primaryAction
		node.Actions = rc.Change.Actions
	}

	// 3. Extract connections/references from configuration expressions and attribute references
	edgeSet := make(map[string]PlanGraphEdge)

	// Collect all known resource addresses for prefix matching
	allAddrs := make([]string, 0, len(nodeMap))
	for addr := range nodeMap {
		allAddrs = append(allAddrs, addr)
	}

	// Check configuration references recursively across all expressions
	var walkConfig func(m *rawConfigModule, modAddr string)
	walkConfig = func(m *rawConfigModule, modAddr string) {
		if m == nil {
			return
		}
		for _, r := range m.Resources {
			sourceAddr := r.Address
			if sourceAddr == "" {
				sourceAddr = r.Type + "." + r.Name
				if modAddr != "" {
					sourceAddr = modAddr + "." + sourceAddr
				}
			}
			refs := extractReferences(r.Expressions)
			for _, ref := range refs {
				targetAddr := resolveReferenceToNode(ref, allAddrs)
				if targetAddr != "" && targetAddr != sourceAddr && nodeMap[targetAddr] != nil {
					edgeKey := fmt.Sprintf("%s->%s", sourceAddr, targetAddr)
					edgeSet[edgeKey] = PlanGraphEdge{
						ID:   edgeKey,
						From: sourceAddr,
						To:   targetAddr,
						Type: "references",
					}
				}
			}
		}
		for i := range m.ChildModules {
			walkConfig(&m.ChildModules[i], modAddr)
		}
	}
	walkConfig(plan.Configuration.RootModule, "")

	// 4. Infer implicit relationships and architectural bindings from attribute values
	// (handles string, array of strings, nested dictionaries, VPC/Subnet/Gateway/ASG bindings)
	for addr, node := range nodeMap {
		for attrKey, attrVal := range node.Values {
			referencedAddrs := findReferencedAddresses(attrVal, nodeMap, addr)
			relType := inferRelationshipType(attrKey)
			for _, targetAddr := range referencedAddrs {
				if targetAddr != addr && nodeMap[targetAddr] != nil {
					edgeKey := fmt.Sprintf("%s->%s", addr, targetAddr)
					if _, exists := edgeSet[edgeKey]; !exists {
						edgeSet[edgeKey] = PlanGraphEdge{
							ID:   edgeKey,
							From: addr,
							To:   targetAddr,
							Type: relType,
						}
					}
				}
			}
		}
	}

	nodes := make([]PlanGraphNode, 0, len(nodeMap))
	for _, n := range nodeMap {
		nodes = append(nodes, *n)
	}
	sort.Slice(nodes, func(i, j int) bool {
		return nodes[i].Address < nodes[j].Address
	})

	edges := make([]PlanGraphEdge, 0, len(edgeSet))
	for _, e := range edgeSet {
		edges = append(edges, e)
	}
	sort.Slice(edges, func(i, j int) bool {
		return edges[i].ID < edges[j].ID
	})

	summary.Total = len(nodes)
	summary.Edges = len(edges)

	return &PlanGraph{
		Nodes:   nodes,
		Edges:   edges,
		Summary: summary,
	}, nil
}

// extractReferences recursively finds all "references" string arrays inside Terraform configuration expressions.
func extractReferences(v any) []string {
	var results []string
	switch val := v.(type) {
	case map[string]any:
		if refs, ok := val["references"].([]any); ok {
			for _, r := range refs {
				if s, ok := r.(string); ok && s != "" {
					results = append(results, s)
				}
			}
		}
		for _, child := range val {
			results = append(results, extractReferences(child)...)
		}
	case []any:
		for _, item := range val {
			results = append(results, extractReferences(item)...)
		}
	}
	return results
}

// findReferencedAddresses checks whether an attribute value (string, []any, etc.) points to another known resource.
func findReferencedAddresses(val any, nodeMap map[string]*PlanGraphNode, selfAddr string) []string {
	var matches []string
	switch v := val.(type) {
	case string:
		str := strings.TrimSpace(v)
		if str == "" {
			return nil
		}
		for targetAddr, targetNode := range nodeMap {
			if targetAddr == selfAddr {
				continue
			}
			// Exact address match (e.g. "aws_vpc.zerg")
			if str == targetAddr {
				matches = append(matches, targetAddr)
				continue
			}
			// Exact resource name match (e.g. "zerg" or "subnet-pub1")
			if targetNode.Name != "" && (str == targetNode.Name || strings.HasSuffix(str, "/"+targetNode.Name)) {
				matches = append(matches, targetAddr)
				continue
			}
			// Suffix segment match (e.g. "aws_subnet.public_1" where target is "module.vpc.aws_subnet.public_1")
			if strings.HasSuffix(targetAddr, "."+str) {
				matches = append(matches, targetAddr)
				continue
			}
		}
	case []any:
		for _, item := range v {
			matches = append(matches, findReferencedAddresses(item, nodeMap, selfAddr)...)
		}
	case map[string]any:
		for _, item := range v {
			matches = append(matches, findReferencedAddresses(item, nodeMap, selfAddr)...)
		}
	}
	return matches
}

func classifyResourceType(resType string) (provider, service string) {
	parts := strings.Split(resType, "_")
	if len(parts) < 2 {
		return "unknown", "unknown"
	}
	provider = parts[0]
	switch provider {
	case "aws":
		service = parts[1]
	case "azurerm", "azure":
		provider = "azure"
		service = parts[1]
	case "google":
		provider = "gcp"
		service = parts[1]
	default:
		service = parts[1]
	}
	return provider, service
}

func isTypeSupported(provider, service, resType string) bool {
	st := &State{
		Resources: []StateResource{{
			Mode: "managed", Type: resType, Name: "check",
		}},
	}
	val := ValidateState(st)
	return val.Supported > 0
}

func resolveReferenceToNode(ref string, knownAddresses []string) string {
	// ref may be "aws_vpc.main.id", "aws_vpc.main", "module.vpc.aws_vpc.this.id"
	for _, addr := range knownAddresses {
		if ref == addr || strings.HasPrefix(ref, addr+".") {
			return addr
		}
	}
	return ""
}

func inferRelationshipType(attrName string) string {
	lower := strings.ToLower(attrName)
	switch {
	case strings.Contains(lower, "vpc"):
		return "vpc"
	case strings.Contains(lower, "subnet"):
		return "subnet"
	case strings.Contains(lower, "security_group"):
		return "security_group"
	case strings.Contains(lower, "role"):
		return "role"
	case strings.Contains(lower, "target") || strings.Contains(lower, "backend"):
		return "target"
	case strings.Contains(lower, "gateway"):
		return "gateway"
	case strings.Contains(lower, "load_balancer") || strings.Contains(lower, "lb_"):
		return "load_balancer"
	case strings.Contains(lower, "route"):
		return "route"
	default:
		return "references"
	}
}
