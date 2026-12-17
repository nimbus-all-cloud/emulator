package adminapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/featuregate"
)

func TestHandleFeaturesDefaultsAndOverrides(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		mux := Router(Deps{})
		req := httptest.NewRequest(http.MethodGet, "/features", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var payload struct {
			Features map[string]bool `json:"features"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if !payload.Features["dashboard"] || !payload.Features["dashboard_topology"] || !payload.Features["dashboard_marketplace"] {
			t.Fatalf("expected default true features, got %v", payload.Features)
		}
	})

	t.Run("overrides", func(t *testing.T) {
		mux := Router(Deps{
			Features: featuregate.Static(map[featuregate.Key]bool{
				featuregate.DashboardTopology:     false,
				featuregate.DashboardServiceIcons: false,
			}),
		})
		req := httptest.NewRequest(http.MethodGet, "/features", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var payload struct {
			Features map[string]bool `json:"features"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if payload.Features["dashboard_topology"] || payload.Features["dashboard_service_icons"] {
			t.Fatalf("expected overridden features false, got %v", payload.Features)
		}
		if !payload.Features["dashboard_sidebar"] {
			t.Fatalf("expected unset feature to remain true, got %v", payload.Features)
		}
	})
}
