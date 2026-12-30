// Package featuregate provides Nimbus's feature delivery seam.
//
// The environment evaluator is an immutable startup snapshot. The optional
// Flagsmith evaluator caches polled values without request-path network calls. Core correctness, authentication, authorization, migrations,
// licensing, and destructive operations must never depend on a feature gate.
package featuregate

import (
	"fmt"
	"os"
	"strings"
)

// Key identifies a remotely deliverable product surface.
type Key string

const (
	// Dashboard controls the embedded operational dashboard. It defaults on in
	// the all-in-one distribution and remains reversible for recovery/testing.
	Dashboard Key = "dashboard"
	// Dashboard module presentation gates (default on, Flagsmith-backed).
	DashboardTopology              Key = "dashboard_topology"
	DashboardTerraformImport       Key = "dashboard_terraform_import"
	DashboardSidebar               Key = "dashboard_sidebar"
	DashboardServiceIcons          Key = "dashboard_service_icons"
	DashboardServiceCatalog        Key = "dashboard_service_catalog"
	DashboardResourceSelection     Key = "dashboard_resource_selection"
	DashboardOverviewLayout        Key = "dashboard_overview_layout"
	DashboardMarketplace           Key = "dashboard_marketplace"
	DashboardSideMenuOverview      Key = "dashboard_side_menu_overview"
	DashboardSideMenuResources     Key = "dashboard_side_menu_resources"
	DashboardSideMenuTopology      Key = "dashboard_side_menu_topology"
	DashboardSideMenuServices      Key = "dashboard_side_menu_services"
	DashboardSideMenuRequests      Key = "dashboard_side_menu_requests"
	DashboardSideMenuObservability Key = "dashboard_side_menu_observability"
	DashboardSideMenuGovernance    Key = "dashboard_side_menu_governance"
	DashboardSideMenuFidelity      Key = "dashboard_side_menu_fidelity"
	DashboardSideMenuSessions      Key = "dashboard_side_menu_sessions"
	DashboardSideMenuCost          Key = "dashboard_side_menu_cost"
	DashboardSideMenuTerraform     Key = "dashboard_side_menu_terraform"
	DashboardSideMenuMarketplace   Key = "dashboard_side_menu_marketplace"
	DashboardSideMenuChaos         Key = "dashboard_side_menu_chaos"
	DashboardSideMenuWorkspaces    Key = "dashboard_side_menu_workspaces"
	DashboardSideMenuSettings      Key = "dashboard_side_menu_settings"
	MarketplaceComparisons         Key = "marketplace_engine_comparison_reports"
	PublicConformancePortal        Key = "public_conformance_score_portal"
)

// Gate answers whether a feature is currently available for this process.
type Gate interface {
	Enabled(Key) bool
}

type definition struct {
	env       string
	defaultOn bool
}

var definitions = map[Key]definition{
	Dashboard:                      {env: "NIMBUS_DASHBOARD_ENABLED", defaultOn: true},
	DashboardTopology:              {env: "NIMBUS_FEATURE_TOPOLOGY", defaultOn: true},
	DashboardTerraformImport:       {env: "NIMBUS_FEATURE_TERRAFORM_IMPORT", defaultOn: true},
	DashboardSidebar:               {env: "NIMBUS_FEATURE_SIDEBAR", defaultOn: true},
	DashboardServiceIcons:          {env: "NIMBUS_FEATURE_SERVICE_ICONS", defaultOn: true},
	DashboardServiceCatalog:        {env: "NIMBUS_FEATURE_SERVICE_CATALOG", defaultOn: true},
	DashboardResourceSelection:     {env: "NIMBUS_FEATURE_RESOURCE_SELECTION", defaultOn: true},
	DashboardOverviewLayout:        {env: "NIMBUS_FEATURE_OVERVIEW_LAYOUT", defaultOn: true},
	DashboardMarketplace:           {env: "NIMBUS_FEATURE_MARKETPLACE", defaultOn: true},
	DashboardSideMenuOverview:      {env: "NIMBUS_FEATURE_SIDE_MENU_OVERVIEW", defaultOn: true},
	DashboardSideMenuResources:     {env: "NIMBUS_FEATURE_SIDE_MENU_RESOURCES", defaultOn: true},
	DashboardSideMenuTopology:      {env: "NIMBUS_FEATURE_SIDE_MENU_TOPOLOGY", defaultOn: true},
	DashboardSideMenuServices:      {env: "NIMBUS_FEATURE_SIDE_MENU_SERVICES", defaultOn: true},
	DashboardSideMenuRequests:      {env: "NIMBUS_FEATURE_SIDE_MENU_REQUESTS", defaultOn: true},
	DashboardSideMenuObservability: {env: "NIMBUS_FEATURE_SIDE_MENU_OBSERVABILITY", defaultOn: true},
	DashboardSideMenuGovernance:    {env: "NIMBUS_FEATURE_SIDE_MENU_GOVERNANCE", defaultOn: true},
	DashboardSideMenuFidelity:      {env: "NIMBUS_FEATURE_SIDE_MENU_FIDELITY", defaultOn: true},
	DashboardSideMenuSessions:      {env: "NIMBUS_FEATURE_SIDE_MENU_SESSIONS", defaultOn: true},
	DashboardSideMenuCost:          {env: "NIMBUS_FEATURE_SIDE_MENU_COST", defaultOn: true},
	DashboardSideMenuTerraform:     {env: "NIMBUS_FEATURE_SIDE_MENU_TERRAFORM", defaultOn: true},
	DashboardSideMenuMarketplace:   {env: "NIMBUS_FEATURE_SIDE_MENU_MARKETPLACE", defaultOn: true},
	DashboardSideMenuChaos:         {env: "NIMBUS_FEATURE_SIDE_MENU_CHAOS", defaultOn: true},
	DashboardSideMenuWorkspaces:    {env: "NIMBUS_FEATURE_SIDE_MENU_WORKSPACES", defaultOn: true},
	DashboardSideMenuSettings:      {env: "NIMBUS_FEATURE_SIDE_MENU_SETTINGS", defaultOn: true},
	MarketplaceComparisons:         {env: "NIMBUS_FEATURE_MARKETPLACE_COMPARISONS"},
	PublicConformancePortal:        {env: "NIMBUS_FEATURE_PUBLIC_CONFORMANCE_PORTAL"},
}

// Snapshot returns the current boolean value of every registered feature key.
// It never performs network I/O or exposes provider credentials.
func Snapshot(gate Gate) map[string]bool {
	if gate == nil {
		gate = Defaults()
	}
	out := make(map[string]bool, len(definitions))
	for key := range definitions {
		out[string(key)] = gate.Enabled(key)
	}
	return out
}

// Set is an immutable, process-local gate snapshot.
type Set struct {
	values map[Key]bool
}

// Defaults returns the source-build defaults.
func Defaults() Set {
	return Static(nil)
}

// Static builds a gate snapshot from explicit overrides. Missing known keys
// retain their source-build defaults; unknown keys always evaluate false.
func Static(overrides map[Key]bool) Set {
	values := make(map[Key]bool, len(definitions))
	for key, def := range definitions {
		values[key] = def.defaultOn
	}
	for key, enabled := range overrides {
		if _, known := definitions[key]; known {
			values[key] = enabled
		}
	}
	return Set{values: values}
}

// FromEnv evaluates all built-in gates once from the process environment.
func FromEnv() (Set, error) {
	return FromLookup(os.LookupEnv)
}

// FromLookup is the testable form of FromEnv.
func FromLookup(lookup func(string) (string, bool)) (Set, error) {
	set := Defaults()
	for key, def := range definitions {
		raw, present := lookup(def.env)
		if !present {
			continue
		}
		enabled, err := parseBool(raw)
		if err != nil {
			return Set{}, fmt.Errorf("%s: %w", def.env, err)
		}
		set.values[key] = enabled
	}
	return set, nil
}

// Enabled implements Gate.
func (s Set) Enabled(key Key) bool {
	enabled, known := s.values[key]
	return known && enabled
}

// EnvName returns the environment variable for a known gate.
func EnvName(key Key) string {
	return definitions[key].env
}

func parseBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("expected one of 1, true, yes, on, 0, false, no, or off; got %q", raw)
	}
}
