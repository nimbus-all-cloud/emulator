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
	}
	if len(snap) != len(wantKeys) {
		t.Fatalf("len(Snapshot) = %d, want %d", len(snap), len(wantKeys))
	}
	for _, key := range wantKeys {
		got, ok := snap[string(key)]
		if !ok {
			t.Fatalf("Snapshot missing key %q", key)
		}
		want := key != DashboardTopology && key != DashboardMarketplace
		if got != want {
			t.Fatalf("Snapshot[%q] = %v, want %v", key, got, want)
		}
	}
}
