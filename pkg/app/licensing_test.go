package app

import (
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/licensing"
)

func TestCommercialRuntimeFeatureGates(t *testing.T) {
	t.Setenv("NIMBUS_HA", "1")
	t.Setenv("NIMBUS_OFFLINE", "")
	community := licensing.NewEnforcer(licensing.Community(), licensing.ModeEnforce, false, nil)
	if err := validateCommercialRuntime(community); err == nil {
		t.Fatal("enforced Community HA startup should fail")
	}
	open := licensing.NewEnforcer(licensing.Community(), licensing.ModeOff, false, nil)
	if err := validateCommercialRuntime(open); err != nil {
		t.Fatalf("off mode must preserve upgrade behavior: %v", err)
	}
	enterpriseLicense := &licensing.License{Payload: licensing.Payload{Tier: licensing.TierEnterprise, Subject: "Acme"}, Valid: true}
	enterprise := licensing.NewEnforcer(enterpriseLicense, licensing.ModeEnforce, true, nil)
	if err := validateCommercialRuntime(enterprise); err != nil {
		t.Fatalf("enterprise HA should pass: %v", err)
	}

	t.Setenv("NIMBUS_HA", "")
	t.Setenv("NIMBUS_OFFLINE", "true")
	if err := validateCommercialRuntime(community); err == nil {
		t.Fatal("enforced Community offline delivery should fail")
	}
}
