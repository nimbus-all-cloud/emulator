package licensing

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLicenseRoute(t *testing.T) {
	mux := http.NewServeMux()
	enforcer := NewEnforcer(Community(), ModeOff, false, nil)
	RegisterRoutes(mux, enforcer)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/license", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var body Status
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Tier != TierCommunity || !body.Valid || body.Enforcement != ModeOff || body.State != StateCommunity {
		t.Fatalf("body: %+v", body)
	}
	if body.Features == nil {
		t.Fatal("features must encode as [] rather than null")
	}

	// Method not allowed.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/license", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status %d", rec.Code)
	}
}

func TestLicenseRouteExpired(t *testing.T) {
	lic := &License{Payload: Payload{Tier: TierTeam, Subject: "Acme", ExpiresAt: "2020-01-01T00:00:00Z"}, Valid: false, Expired: true}
	enforcer := NewEnforcer(lic, ModeEnforce, true, nil)
	rec := httptest.NewRecorder()
	Handler(enforcer)(rec, httptest.NewRequest(http.MethodGet, "/api/v1/license", nil))
	var body Status
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Valid || body.Tier != TierTeam || body.ExpiresAt == "" || body.State != StateExpired || !body.ReadOnly {
		t.Fatalf("body: %+v", body)
	}
}
