package adminapi

import (
	"encoding/json"
	"io"
	"net/http"
)

// --- settings ---------------------------------------------------------------

// readSettings loads the whole settings table. Values that hold JSON text
// are decoded to native values; anything else stays a string.
func readSettings(d Deps) (map[string]any, error) {
	rows, err := d.Store.DB().Query(`SELECT key, value FROM settings ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]any{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		var decoded any
		if err := json.Unmarshal([]byte(v), &decoded); err == nil {
			out[k] = decoded
		} else {
			out[k] = v
		}
	}
	return out, rows.Err()
}

// handleGetSettings serves GET /settings.
func (d Deps) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	settings, err := readSettings(d)
	if err != nil {
		d.logErr("read settings", err)
		writeError(w, http.StatusInternalServerError, "read settings failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

// handlePutSettings serves PUT /settings: merge the JSON object body into
// the settings table (upsert per key) and return the full merged view.
func (d Deps) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	if d.Store == nil {
		writeError(w, http.StatusServiceUnavailable, "store unavailable")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "read body failed")
		return
	}
	var patch map[string]any
	if len(body) > 0 {
		if err := json.Unmarshal(body, &patch); err != nil {
			writeError(w, http.StatusBadRequest, "body must be a JSON object")
			return
		}
	}
	for k, v := range patch {
		b, err := json.Marshal(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "value for key "+k+" is not JSON-serializable")
			return
		}
		// ON CONFLICT upsert syntax is shared by SQLite and Postgres.
		if _, err := d.Store.DB().Exec(d.Store.Rebind(
			`INSERT INTO settings(key, value) VALUES (?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value`), k, string(b)); err != nil {
			d.logErr("write setting "+k, err)
			writeError(w, http.StatusInternalServerError, "write settings failed")
			return
		}
	}
	settings, err := readSettings(d)
	if err != nil {
		d.logErr("read settings", err)
		writeError(w, http.StatusInternalServerError, "read settings failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

// --- regions ----------------------------------------------------------------

// Regions is the static per-provider region list (SPEC §8.3); the first
// entry of each list is the provider default.
var Regions = map[string][]string{
	"aws": {
		"us-east-1", "us-east-2", "us-west-1", "us-west-2",
		"eu-west-1", "eu-west-2", "eu-central-1",
		"ap-southeast-1", "ap-southeast-2", "ap-northeast-1",
		"us-gov-west-1", "us-gov-east-1", "cn-north-1", "cn-northwest-1",
	},
	"azure": {
		"eastus", "eastus2", "westus", "westus2",
		"westeurope", "northeurope", "uksouth",
		"southeastasia", "eastasia", "japaneast",
	},
	"gcp": {
		"us-central1", "us-east1", "us-west1", "us-west2",
		"europe-west1", "europe-west2",
		"asia-east1", "asia-southeast1", "asia-northeast1",
		"southamerica-east1",
	},
}

// handleRegions serves GET /regions.
func (d Deps) handleRegions(w http.ResponseWriter, r *http.Request) {
	defaults := map[string]string{}
	for p, list := range Regions {
		if len(list) > 0 {
			defaults[p] = list[0]
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"regions": Regions,
		"default": defaults,
		"partitions": map[string][]string{
			"aws":   {"aws", "aws-us-gov", "aws-cn"},
			"azure": {"azure", "azure-us-government"},
			"gcp":   {"gcp"},
		},
		"selection_headers": map[string]string{
			"region": "X-Nimbus-Region", "partition": "X-Nimbus-Partition",
		},
	})
}
