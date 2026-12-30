package featuregate

import (
	"strings"
	"testing"
)

func TestAllInOneSourceDefaultsToDashboard(t *testing.T) {
	if !Defaults().Enabled(Dashboard) {
		t.Fatal("dashboard source default = disabled, want all-in-one default")
	}
	if Defaults().Enabled(Key("unknown")) {
		t.Fatal("unknown gate = enabled, want fail-closed")
	}
}

func TestFromLookupDefaultsToDashboardWhenUnset(t *testing.T) {
	set, err := FromLookup(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if !set.Enabled(Dashboard) {
		t.Fatal("dashboard environment default = disabled, want all-in-one default")
	}
}

func TestFromLookupAcceptsDocumentedBooleanValues(t *testing.T) {
	for _, tt := range []struct {
		value string
		want  bool
	}{
		{value: "1", want: true},
		{value: "TRUE", want: true},
		{value: " yes ", want: true},
		{value: "on", want: true},
		{value: "0", want: false},
		{value: "False", want: false},
		{value: " no ", want: false},
		{value: "off", want: false},
	} {
		t.Run(tt.value, func(t *testing.T) {
			set, err := FromLookup(func(name string) (string, bool) {
				if name != EnvName(Dashboard) {
					return "", false
				}
				return tt.value, true
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := set.Enabled(Dashboard); got != tt.want {
				t.Fatalf("Enabled(Dashboard) = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFromLookupRejectsInvalidValues(t *testing.T) {
	_, err := FromLookup(func(name string) (string, bool) {
		if name == EnvName(Dashboard) {
			return "sometimes", true
		}
		return "", false
	})
	if err == nil {
		t.Fatal("FromLookup() error = nil, want invalid-value error")
	}
	if !strings.Contains(err.Error(), "NIMBUS_DASHBOARD_ENABLED") || !strings.Contains(err.Error(), "sometimes") {
		t.Fatalf("error = %q, want variable name and invalid value", err)
	}
}

func TestStaticOverride(t *testing.T) {
	set := Static(map[Key]bool{Dashboard: false, Key("unknown"): true})
	if set.Enabled(Dashboard) {
		t.Fatal("dashboard static override = enabled, want disabled")
	}
	if set.Enabled(Key("unknown")) {
		t.Fatal("unknown static override = enabled, want fail-closed")
	}
}

func TestMarketplaceComparisonsDefaultOffAndUseEnvironment(t *testing.T) {
	if Defaults().Enabled(MarketplaceComparisons) {
		t.Fatal("marketplace comparisons source default = enabled")
	}
	set, err := FromLookup(lookupFrom(map[string]string{"NIMBUS_FEATURE_MARKETPLACE_COMPARISONS": "true"}))
	if err != nil || !set.Enabled(MarketplaceComparisons) || EnvName(MarketplaceComparisons) != "NIMBUS_FEATURE_MARKETPLACE_COMPARISONS" {
		t.Fatalf("comparison environment gate = %v, err = %v", set.Enabled(MarketplaceComparisons), err)
	}
}

func TestPublicConformancePortalDefaultsOffAndUsesEnvironment(t *testing.T) {
	if Defaults().Enabled(PublicConformancePortal) {
		t.Fatal("public conformance portal source default = enabled")
	}
	set, err := FromLookup(lookupFrom(map[string]string{"NIMBUS_FEATURE_PUBLIC_CONFORMANCE_PORTAL": "true"}))
	if err != nil || !set.Enabled(PublicConformancePortal) || EnvName(PublicConformancePortal) != "NIMBUS_FEATURE_PUBLIC_CONFORMANCE_PORTAL" {
		t.Fatalf("public portal environment gate = %v, err = %v", set.Enabled(PublicConformancePortal), err)
	}
}

var dashboardSideMenuDefinitions = []struct {
	key Key
	env string
}{
	{DashboardSideMenuOverview, "NIMBUS_FEATURE_SIDE_MENU_OVERVIEW"},
	{DashboardSideMenuResources, "NIMBUS_FEATURE_SIDE_MENU_RESOURCES"},
	{DashboardSideMenuTopology, "NIMBUS_FEATURE_SIDE_MENU_TOPOLOGY"},
	{DashboardSideMenuServices, "NIMBUS_FEATURE_SIDE_MENU_SERVICES"},
	{DashboardSideMenuRequests, "NIMBUS_FEATURE_SIDE_MENU_REQUESTS"},
	{DashboardSideMenuObservability, "NIMBUS_FEATURE_SIDE_MENU_OBSERVABILITY"},
	{DashboardSideMenuGovernance, "NIMBUS_FEATURE_SIDE_MENU_GOVERNANCE"},
	{DashboardSideMenuFidelity, "NIMBUS_FEATURE_SIDE_MENU_FIDELITY"},
	{DashboardSideMenuSessions, "NIMBUS_FEATURE_SIDE_MENU_SESSIONS"},
	{DashboardSideMenuCost, "NIMBUS_FEATURE_SIDE_MENU_COST"},
	{DashboardSideMenuTerraform, "NIMBUS_FEATURE_SIDE_MENU_TERRAFORM"},
	{DashboardSideMenuMarketplace, "NIMBUS_FEATURE_SIDE_MENU_MARKETPLACE"},
	{DashboardSideMenuChaos, "NIMBUS_FEATURE_SIDE_MENU_CHAOS"},
	{DashboardSideMenuWorkspaces, "NIMBUS_FEATURE_SIDE_MENU_WORKSPACES"},
	{DashboardSideMenuSettings, "NIMBUS_FEATURE_SIDE_MENU_SETTINGS"},
}

func TestDashboardSideMenuDefinitionsAndIndependentEnvironmentOverrides(t *testing.T) {
	for _, tt := range dashboardSideMenuDefinitions {
		t.Run(string(tt.key), func(t *testing.T) {
			if EnvName(tt.key) != tt.env {
				t.Fatalf("EnvName(%q) = %q, want %q", tt.key, EnvName(tt.key), tt.env)
			}
			if !Defaults().Enabled(tt.key) {
				t.Fatal("source default = disabled, want enabled")
			}
			set, err := FromLookup(lookupFrom(map[string]string{tt.env: "false"}))
			if err != nil {
				t.Fatal(err)
			}
			if set.Enabled(tt.key) {
				t.Fatal("environment override = enabled, want disabled")
			}
			for _, other := range dashboardSideMenuDefinitions {
				if other.key != tt.key && !set.Enabled(other.key) {
					t.Fatalf("unrelated key %q was disabled", other.key)
				}
			}
		})
	}
}

func TestSnapshotIncludesAllDashboardFeatureKeys(t *testing.T) {
	snap := Snapshot(Static(map[Key]bool{
		DashboardTopology:    false,
		DashboardMarketplace: false,
	}))
	wantKeys := []Key{
		Dashboard,
		DashboardTopology,
		DashboardTerraformImport,
		DashboardSidebar,
		DashboardServiceIcons,
		DashboardServiceCatalog,
		DashboardResourceSelection,
		DashboardOverviewLayout,
		DashboardMarketplace,
		MarketplaceComparisons,
		PublicConformancePortal,
	}
	for _, definition := range dashboardSideMenuDefinitions {
		wantKeys = append(wantKeys, definition.key)
	}
	if len(snap) != len(wantKeys) {
		t.Fatalf("len(Snapshot) = %d, want %d", len(snap), len(wantKeys))
	}
	for _, key := range wantKeys {
		got, ok := snap[string(key)]
		if !ok {
			t.Fatalf("Snapshot missing key %q", key)
		}
		want := key != DashboardTopology && key != DashboardMarketplace && key != MarketplaceComparisons && key != PublicConformancePortal
		if got != want {
			t.Fatalf("Snapshot[%q] = %v, want %v", key, got, want)
		}
	}
}
