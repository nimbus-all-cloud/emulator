package app

import (
	"strings"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/featuregate"
)

func TestNewRejectsInvalidDashboardGateBeforeOpeningState(t *testing.T) {
	t.Setenv("NIMBUS_DASHBOARD_ENABLED", "sometimes")

	application, err := New(Options{})
	if application != nil {
		application.Store().Close()
		t.Fatal("New() returned an application for invalid feature configuration")
	}
	if err == nil {
		t.Fatal("New() error = nil, want invalid feature configuration")
	}
	if !strings.Contains(err.Error(), "feature configuration") ||
		!strings.Contains(err.Error(), "NIMBUS_DASHBOARD_ENABLED") ||
		!strings.Contains(err.Error(), "sometimes") {
		t.Fatalf("New() error = %q, want actionable dashboard gate error", err)
	}
}

func TestNewFallsBackWhenFlagsmithHasNoServerKey(t *testing.T) {
	t.Setenv("NIMBUS_FLAGSMITH_ENABLED", "1")
	t.Setenv("NIMBUS_FLAGSMITH_SERVER_KEY", "")
	t.Setenv("NIMBUS_DASHBOARD_ENABLED", "0")

	application, err := New(Options{})
	if err != nil {
		t.Fatalf("New() error = %v, want environment fallback", err)
	}
	defer application.Shutdown(t.Context())
	if application.FeatureEnabled(featuregate.Dashboard) {
		t.Fatal("missing Flagsmith key did not retain the dashboard environment fallback")
	}
}

func TestResolveFeaturesDoesNotOwnInjectedGate(t *testing.T) {
	injected := featuregate.Static(map[featuregate.Key]bool{featuregate.Dashboard: false})
	gate, owned, err := resolveFeatures(Options{Features: injected}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if owned != nil || gate.Enabled(featuregate.Dashboard) {
		t.Fatal("injected gate was replaced or marked app-owned")
	}
}
