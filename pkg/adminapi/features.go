package adminapi

import (
	"encoding/json"
	"net/http"

	"github.com/nimbus-all-cloud/emulator/pkg/featuregate"
)

func (d Deps) handleFeatures(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"features": featuregate.Snapshot(d.Features),
	})
}
