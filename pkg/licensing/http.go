package licensing

import (
	"encoding/json"
	"net/http"
)

// Handler reports the loaded license status.
func Handler(enforcer *Enforcer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(enforcer.Status())
	}
}

// RegisterRoutes mounts the license status endpoint on the root mux
// (called from app.New at the LICENSING marker):
//
//	licensing.RegisterRoutes(root, enforcer)
func RegisterRoutes(mux *http.ServeMux, enforcer *Enforcer) {
	mux.HandleFunc("GET /api/v1/license", Handler(enforcer))
}
