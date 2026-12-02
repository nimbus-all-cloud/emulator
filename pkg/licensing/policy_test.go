package licensing

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestParseMode(t *testing.T) {
	for input, want := range map[string]Mode{"": ModeOff, "off": ModeOff, "WARN": ModeWarn, " enforce ": ModeEnforce} {
		got, err := ParseMode(input)
		if err != nil || got != want {
			t.Fatalf("ParseMode(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	if _, err := ParseMode("permissive"); err == nil {
		t.Fatal("unknown enforcement mode must fail")
	}
}

func TestTierFeaturesAndExplicitOverride(t *testing.T) {
	team := NewEnforcer(&License{Payload: Payload{Tier: TierTeam, Subject: "Acme"}, Valid: true}, ModeEnforce, true, nil)
	if !team.Authorize(FeaturePods, http.MethodPost).Allowed {
		t.Fatal("team should own state pods")
	}
	if team.Authorize(FeatureGovernance, http.MethodPost).Allowed {
		t.Fatal("team must not own enterprise governance")
	}
	override := NewEnforcer(&License{Payload: Payload{Tier: TierTeam, Subject: "Acme", Features: []Feature{FeatureGovernance}}, Valid: true}, ModeEnforce, true, nil)
	if !override.Authorize(FeatureGovernance, http.MethodPost).Allowed || override.Authorize(FeaturePods, http.MethodPost).Allowed {
		t.Fatal("explicit features must replace tier defaults")
	}
}

func TestEnforcementModes(t *testing.T) {
	community := Community()
	if decision := NewEnforcer(community, ModeOff, false, nil).Authorize(FeatureFidelity, http.MethodPost); !decision.Allowed || decision.Warn {
		t.Fatalf("off decision = %+v", decision)
	}
	if decision := NewEnforcer(community, ModeWarn, false, nil).Authorize(FeatureFidelity, http.MethodPost); !decision.Allowed || !decision.Warn {
		t.Fatalf("warn decision = %+v", decision)
	}
	if decision := NewEnforcer(community, ModeEnforce, false, nil).Authorize(FeatureFidelity, http.MethodPost); decision.Allowed || decision.Code != "license_required" {
		t.Fatalf("enforce decision = %+v", decision)
	}
	if decision := NewEnforcer(community, ModeEnforce, false, nil).Authorize(FeatureFidelity, http.MethodDelete); !decision.Allowed {
		t.Fatalf("cleanup must remain allowed: %+v", decision)
	}
}

func TestOfflineGraceAndSafeExpiry(t *testing.T) {
	base := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	license := &License{Payload: Payload{
		Tier: TierEnterprise, Subject: "Acme", ExpiresAt: base.Format(time.RFC3339), OfflineGraceDays: 7,
	}, Valid: true}
	enforcer := NewEnforcer(license, ModeEnforce, true, nil)
	enforcer.SetNow(func() time.Time { return base.Add(6 * 24 * time.Hour) })
	if status := enforcer.Status(); status.State != StateGrace || status.ReadOnly {
		t.Fatalf("grace status = %+v", status)
	}
	if decision := enforcer.Authorize(FeatureGovernance, http.MethodPost); !decision.Allowed || !decision.Warn {
		t.Fatalf("grace mutation = %+v", decision)
	}
	enforcer.SetNow(func() time.Time { return base.Add(8 * 24 * time.Hour) })
	if decision := enforcer.Authorize(FeatureGovernance, http.MethodPost); decision.Allowed || decision.Code != "license_read_only" {
		t.Fatalf("post-grace mutation = %+v", decision)
	}
	if decision := enforcer.Authorize(FeatureGovernance, http.MethodGet); !decision.Allowed {
		t.Fatalf("post-grace reads must survive: %+v", decision)
	}
}

func TestInvalidConfiguredLicenseState(t *testing.T) {
	enforcer := NewEnforcer(Community(), ModeEnforce, true, errors.New("bad signature: /secret/path"))
	status := enforcer.Status()
	if status.State != StateInvalid || status.Error == "" || status.Subject != "community" {
		t.Fatalf("status = %+v", status)
	}
	if decision := enforcer.Authorize(FeaturePods, http.MethodPost); decision.Allowed {
		t.Fatalf("invalid configured license should reject paid mutation: %+v", decision)
	}
}

func TestWorkspaceLimit(t *testing.T) {
	license := &License{Payload: Payload{Tier: TierTeam, Subject: "Acme", MaxWorkspaces: 2}, Valid: true}
	enforcer := NewEnforcer(license, ModeEnforce, true, nil)
	if decision := enforcer.AuthorizeWorkspaceCreate(1); !decision.Allowed {
		t.Fatalf("below cap = %+v", decision)
	}
	if decision := enforcer.AuthorizeWorkspaceCreate(2); decision.Allowed || decision.Code != "license_workspace_limit" {
		t.Fatalf("at cap = %+v", decision)
	}
	if decision := NewEnforcer(license, ModeOff, true, nil).AuthorizeWorkspaceCreate(2); !decision.Allowed {
		t.Fatalf("off mode must ignore cap: %+v", decision)
	}
}

func TestRequiredFeature(t *testing.T) {
	cases := map[string]Feature{
		"/workspaces/acme":    FeatureWorkspaces,
		"/api/v1/pods/demo":   FeaturePods,
		"/chaos/rules":        FeatureChaos,
		"/sessions":           FeatureSessions,
		"/analytics/requests": FeatureObservability,
		"/events":             FeatureEvents,
		"/webhooks":           FeatureEvents,
		"/mock/payments":      FeatureMocks,
		"/mocks":              FeatureMocks,
		"/auth/saml/login":    FeatureIdentity,
		"/scim/v2/Users":      FeatureIdentity,
		"/governance/quotas":  FeatureGovernance,
		"/fidelity/captures":  FeatureFidelity,
		"/resources":          "",
	}
	for path, want := range cases {
		if got := RequiredFeature(path); got != want {
			t.Errorf("RequiredFeature(%q) = %q, want %q", path, got, want)
		}
	}
}
