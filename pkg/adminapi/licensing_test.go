package adminapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/licensing"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

func licensingStore(t *testing.T) *db.Store {
	t.Helper()
	store, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyMigrations(workspaces.Migrations()); err != nil {
		store.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func TestLicenseGuardBlocksPaidMutationButKeepsCleanup(t *testing.T) {
	deps := Deps{Store: licensingStore(t), License: licensing.NewEnforcer(licensing.Community(), licensing.ModeEnforce, false, nil)}
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	handler := licenseGuard(deps, next)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/governance/quotas", nil))
	if recorder.Code != http.StatusPaymentRequired {
		t.Fatalf("POST status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || body["error"] != "license_required" {
		t.Fatalf("body = %v err=%v", body, err)
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodDelete, "/governance/quotas/demo", nil))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("DELETE status = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestLicenseGuardWorkspaceCapExcludesDefault(t *testing.T) {
	store := licensingStore(t)
	license := &licensing.License{Payload: licensing.Payload{Tier: licensing.TierTeam, Subject: "Acme", MaxWorkspaces: 1}, Valid: true}
	deps := Deps{Store: store, License: licensing.NewEnforcer(license, licensing.ModeEnforce, true, nil)}
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	handler := licenseGuard(deps, next)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/workspaces", nil))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("first named workspace should fit: %d %s", recorder.Code, recorder.Body.String())
	}
	if _, err := workspaces.New(store).Create("one", "One", "", ""); err != nil {
		t.Fatal(err)
	}
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/workspaces", nil))
	if recorder.Code != http.StatusPaymentRequired {
		t.Fatalf("cap status = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestLicenseGuardOnlyCommunityWorkspaceReadsListAndDefault(t *testing.T) {
	deps := Deps{Store: licensingStore(t), License: licensing.NewEnforcer(licensing.Community(), licensing.ModeEnforce, false, nil)}
	handler := licenseGuard(deps, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for _, path := range []string{"/workspaces", "/workspaces/default", "/workspaces/default/services"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusNoContent {
			t.Errorf("GET %s = %d, want Community read", path, recorder.Code)
		}
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/workspaces/paid", nil))
	if recorder.Code != http.StatusPaymentRequired {
		t.Fatalf("named workspace GET = %d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestLicenseGuardWarnModeHeaders(t *testing.T) {
	deps := Deps{Store: licensingStore(t), License: licensing.NewEnforcer(licensing.Community(), licensing.ModeWarn, false, nil)}
	handler := licenseGuard(deps, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/fidelity/captures", nil))
	if recorder.Code != http.StatusNoContent || recorder.Header().Get("X-Nimbus-License-Warning") == "" {
		t.Fatalf("warn response = %d headers=%v", recorder.Code, recorder.Header())
	}
}

func TestExpiredEnterpriseKeepsSAMLRecoveryLogin(t *testing.T) {
	license := &licensing.License{Payload: licensing.Payload{
		Tier: licensing.TierEnterprise, Subject: "Acme", ExpiresAt: "2026-08-01T00:00:00Z",
	}, Valid: false, Expired: true}
	enforcer := licensing.NewEnforcer(license, licensing.ModeEnforce, true, nil)
	enforcer.SetNow(func() time.Time { return time.Date(2026, 8, 30, 0, 0, 0, 0, time.UTC) })
	deps := Deps{Store: licensingStore(t), License: enforcer}
	handler := licenseGuard(deps, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/auth/saml/callback", nil))
	if recorder.Code != http.StatusNoContent || recorder.Header().Get("X-Nimbus-License-Warning") != "license_read_only" {
		t.Fatalf("SAML recovery = %d headers=%v body=%s", recorder.Code, recorder.Header(), recorder.Body.String())
	}
}
