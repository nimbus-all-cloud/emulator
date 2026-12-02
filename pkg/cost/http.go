package cost

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

// RegisterRoutes mounts the cost engine HTTP endpoints (SPEC §8.3/§8.5):
//
//	GET /api/v1/cost/summary                 -> Breakdown JSON (fresh Scan)
//	GET /api/v1/cost/export?format=csv|json  -> file download
//	GET /api/v1/cost/state-files?provider=&bucket=   -> objects in a bucket
//	POST /api/v1/cost/estimate-state         -> price *.tfstate objects
//
// The mux is expected to be rooted at the server level with absolute
// /api/v1 paths; main wires it in cmd/server.
func RegisterRoutes(mux *http.ServeMux, st *db.Store) {
	mux.HandleFunc("GET /api/v1/cost/summary", func(w http.ResponseWriter, r *http.Request) {
		b, err := ScanContext(r.Context(), st)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, b)
	})
	mux.HandleFunc("GET /api/v1/cost/state-files", func(w http.ResponseWriter, r *http.Request) {
		provider := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("provider")))
		bucket := r.URL.Query().Get("bucket")
		if provider == "" || bucket == "" {
			writeError(w, http.StatusBadRequest, fmt.Errorf("cost: provider and bucket query parameters are required"))
			return
		}
		objects, err := ListStateObjects(r.Context(), st, provider, bucket)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"provider": provider,
			"bucket":   bucket,
			"objects":  objects,
		})
	})
	mux.HandleFunc("POST /api/v1/cost/estimate-state", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Sources []StateSource `json:"sources"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
		if err := dec.Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("cost: invalid request body: %w", err))
			return
		}
		for i := range req.Sources {
			if req.Sources[i].Provider == "" || req.Sources[i].Bucket == "" || req.Sources[i].Key == "" {
				writeError(w, http.StatusBadRequest, fmt.Errorf("cost: every source needs provider, bucket and key"))
				return
			}
			req.Sources[i].Provider = strings.ToLower(strings.TrimSpace(req.Sources[i].Provider))
		}
		est, err := EstimateStateBreakdown(r.Context(), st, req.Sources)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, est)
	})
	mux.HandleFunc("GET /api/v1/cost/export", func(w http.ResponseWriter, r *http.Request) {
		b, err := ScanContext(r.Context(), st)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		switch r.URL.Query().Get("format") {
		case "csv":
			writeCSV(w, b)
		case "json", "":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Disposition", `attachment; filename="nimbus-cost.json"`)
			json.NewEncoder(w).Encode(b)
		default:
			writeError(w, http.StatusBadRequest,
				fmt.Errorf("cost: unsupported export format %q (want csv|json)", r.URL.Query().Get("format")))
		}
	})
}

func writeCSV(w http.ResponseWriter, b *Breakdown) {
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", `attachment; filename="nimbus-cost.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"provider", "service", "type", "name", "monthly_usd", "notes"})
	for _, rc := range b.PerResource {
		_ = cw.Write([]string{
			rc.Provider, rc.Service, rc.Type, rc.Name,
			strconv.FormatFloat(rc.Monthly, 'f', 4, 64),
			rc.Notes,
		})
	}
	cw.Flush()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
