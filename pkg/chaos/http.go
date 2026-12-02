package chaos

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// maxBodyBytes caps chaos API request bodies (1 MiB).
const maxBodyBytes = 1 << 20

// RegisterRoutes mounts the chaos admin API (SPEC-PHASE2 §3):
//
//	GET    /api/v1/chaos/rules
//	POST   /api/v1/chaos/rules
//	PATCH  /api/v1/chaos/rules/{id}
//	DELETE /api/v1/chaos/rules/{id}
//	GET    /api/v1/chaos/clock
//	POST   /api/v1/chaos/clock
//	DELETE /api/v1/chaos/clock
//	GET    /api/v1/chaos/scenarios
//	POST   /api/v1/chaos/scenarios
//	PATCH  /api/v1/chaos/scenarios/{id}
//	DELETE /api/v1/chaos/scenarios/{id}
//	POST   /api/v1/chaos/scenarios/{id}/reset
func RegisterRoutes(mux *http.ServeMux, e *Engine) {
	mux.HandleFunc("GET /api/v1/chaos/rules", e.handleListRules)
	mux.HandleFunc("POST /api/v1/chaos/rules", e.handleCreateRule)
	mux.HandleFunc("PATCH /api/v1/chaos/rules/{id}", e.handlePatchRule)
	mux.HandleFunc("DELETE /api/v1/chaos/rules/{id}", e.handleDeleteRule)
	mux.HandleFunc("GET /api/v1/chaos/clock", e.handleGetClock)
	mux.HandleFunc("POST /api/v1/chaos/clock", e.handleSetClock)
	mux.HandleFunc("DELETE /api/v1/chaos/clock", e.handleResetClock)
	mux.HandleFunc("GET /api/v1/chaos/scenarios", e.handleListScenarios)
	mux.HandleFunc("POST /api/v1/chaos/scenarios", e.handleCreateScenario)
	mux.HandleFunc("PATCH /api/v1/chaos/scenarios/{id}", e.handlePatchScenario)
	mux.HandleFunc("DELETE /api/v1/chaos/scenarios/{id}", e.handleDeleteScenario)
	mux.HandleFunc("POST /api/v1/chaos/scenarios/{id}/reset", e.handleResetScenario)
}

func (e *Engine) handleListScenarios(w http.ResponseWriter, r *http.Request) {
	scenarios, err := e.ListScenariosContext(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list scenarios failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"scenarios": scenarios})
}

func (e *Engine) handleCreateScenario(w http.ResponseWriter, r *http.Request) {
	var input Scenario
	if err := decodeBody(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := e.CreateScenarioContext(r.Context(), input)
	if err != nil {
		writeScenarioError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

type patchScenarioRequest struct {
	Name        *string         `json:"name"`
	Namespace   *string         `json:"namespace"`
	Provider    *string         `json:"provider"`
	Service     *string         `json:"service"`
	PathPattern *string         `json:"path_pattern"`
	Enabled     *bool           `json:"enabled"`
	Repeat      *bool           `json:"repeat"`
	Steps       *[]ScenarioStep `json:"steps"`
	ResetState  bool            `json:"reset_state"`
}

func (e *Engine) handlePatchScenario(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	scenario, err := e.GetScenarioContext(r.Context(), id)
	if err != nil {
		writeScenarioError(w, err)
		return
	}
	var patch patchScenarioRequest
	if err := decodeBody(w, r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if patch.Name != nil {
		scenario.Name = *patch.Name
	}
	if patch.Namespace != nil {
		scenario.Namespace = *patch.Namespace
	}
	if patch.Provider != nil {
		scenario.Provider = *patch.Provider
	}
	if patch.Service != nil {
		scenario.Service = *patch.Service
	}
	if patch.PathPattern != nil {
		scenario.PathPattern = *patch.PathPattern
	}
	if patch.Enabled != nil {
		scenario.Enabled = *patch.Enabled
	}
	if patch.Repeat != nil {
		scenario.Repeat = *patch.Repeat
	}
	reset := patch.ResetState
	if patch.Steps != nil {
		scenario.Steps = *patch.Steps
		reset = true
	}
	updated, err := e.UpdateScenarioContext(r.Context(), id, scenario, reset)
	if err != nil {
		writeScenarioError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (e *Engine) handleDeleteScenario(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := e.DeleteScenarioContext(r.Context(), id); err != nil {
		writeScenarioError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (e *Engine) handleResetScenario(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	scenario, err := e.ResetScenarioContext(r.Context(), id)
	if err != nil {
		writeScenarioError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, scenario)
}

func writeScenarioError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrScenarioNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrScenarioConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrScenarioInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "scenario operation failed")
	}
}

func (e *Engine) handleListRules(w http.ResponseWriter, r *http.Request) {
	rules, err := e.ListRulesContext(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rules})
}

func (e *Engine) handleCreateRule(w http.ResponseWriter, r *http.Request) {
	var in Rule
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.ErrorRate < 0 || in.ErrorRate > 1 {
		writeError(w, http.StatusBadRequest, "error_rate must be between 0 and 1")
		return
	}
	if in.LatencyMS < 0 {
		writeError(w, http.StatusBadRequest, "latency_ms must be >= 0")
		return
	}
	if in.ErrorStatus != 0 && (in.ErrorStatus < 100 || in.ErrorStatus > 599) {
		writeError(w, http.StatusBadRequest, "error_status must be an HTTP status code")
		return
	}
	in.ID = 0
	in.Enabled = true
	created, err := e.CreateRuleContext(r.Context(), in)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// patchRuleRequest carries optional fields for PATCH (nil = leave unchanged).
type patchRuleRequest struct {
	Namespace   *string  `json:"namespace"`
	Provider    *string  `json:"provider"`
	Service     *string  `json:"service"`
	PathPattern *string  `json:"path_pattern"`
	LatencyMS   *int     `json:"latency_ms"`
	ErrorRate   *float64 `json:"error_rate"`
	ErrorStatus *int     `json:"error_status"`
	ErrorBody   *string  `json:"error_body"`
	Enabled     *bool    `json:"enabled"`
}

func (e *Engine) handlePatchRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var p patchRuleRequest
	if err := decodeBody(w, r, &p); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rule, err := e.GetRuleContext(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if p.Namespace != nil {
		rule.Namespace = *p.Namespace
	}
	if p.Provider != nil {
		rule.Provider = *p.Provider
	}
	if p.Service != nil {
		rule.Service = *p.Service
	}
	if p.PathPattern != nil {
		rule.PathPattern = *p.PathPattern
	}
	if p.LatencyMS != nil {
		rule.LatencyMS = *p.LatencyMS
	}
	if p.ErrorRate != nil {
		rule.ErrorRate = *p.ErrorRate
	}
	if p.ErrorStatus != nil {
		rule.ErrorStatus = *p.ErrorStatus
	}
	if p.ErrorBody != nil {
		rule.ErrorBody = *p.ErrorBody
	}
	if p.Enabled != nil {
		rule.Enabled = *p.Enabled
	}
	if rule.ErrorRate < 0 || rule.ErrorRate > 1 {
		writeError(w, http.StatusBadRequest, "error_rate must be between 0 and 1")
		return
	}
	if err := e.UpdateRuleContext(r.Context(), id, rule); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

func (e *Engine) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := e.DeleteRuleContext(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (e *Engine) handleGetClock(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, e.ClockContext(r.Context()))
}

// setClockRequest is the POST /api/v1/chaos/clock body. Frozen=true freezes
// the clock at Time (or now when empty); otherwise Rate scales time from
// the anchor Time (or now when empty).
type setClockRequest struct {
	Frozen bool    `json:"frozen"`
	Time   string  `json:"time"` // RFC3339
	Rate   float64 `json:"rate"`
}

func (e *Engine) handleSetClock(w http.ResponseWriter, r *http.Request) {
	var in setClockRequest
	if err := decodeBody(w, r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var at time.Time
	if in.Time != "" {
		t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(in.Time))
		if err != nil {
			writeError(w, http.StatusBadRequest, "time must be RFC3339: "+err.Error())
			return
		}
		at = t
	}
	if !in.Frozen && in.Rate < 0 {
		writeError(w, http.StatusBadRequest, "rate must be >= 0")
		return
	}
	if err := e.SetClockContext(r.Context(), in.Frozen, at, in.Rate); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, e.ClockContext(r.Context()))
}

func (e *Engine) handleResetClock(w http.ResponseWriter, r *http.Request) {
	if err := e.ResetClockContext(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, e.ClockContext(r.Context()))
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid rule id")
		return 0, false
	}
	return id, true
}

func decodeBody(w http.ResponseWriter, r *http.Request, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxBodyBytes {
		return &http.MaxBytesError{Limit: maxBodyBytes}
	}
	if len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, v)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
