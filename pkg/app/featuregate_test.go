package app

import (
	"strings"
	"testing"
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
