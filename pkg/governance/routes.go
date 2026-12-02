package governance

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// RegisterRoutes mounts the workspace-scoped enterprise governance surface.
// The app wraps this mux in adminapi.ProtectRoot, so authentication, strict
// workspace selection, RBAC, and mutation audit are shared with every API.
func RegisterRoutes(mux *http.ServeMux, engine *Engine) {
	mux.HandleFunc("GET /api/v1/governance/status", engine.handleStatus)
	mux.HandleFunc("GET /api/v1/governance/quota", engine.handleGetQuota)
	mux.HandleFunc("PUT /api/v1/governance/quota", engine.handlePutQuota)
	mux.HandleFunc("GET /api/v1/governance/usage", engine.handleUsage)
	mux.HandleFunc("GET /api/v1/governance/usage/export", engine.handleUsageExport)
	mux.HandleFunc("GET /api/v1/governance/locks", engine.handleListLocks)
	mux.HandleFunc("POST /api/v1/governance/locks", engine.handleCreateLock)
	mux.HandleFunc("DELETE /api/v1/governance/locks/{id}", engine.handleDeleteLock)
	mux.HandleFunc("GET /api/v1/governance/retention/runs", engine.handleRetentionRuns)
	mux.HandleFunc("POST /api/v1/governance/retention/runs", engine.handleRunRetention)
	mux.HandleFunc("GET /api/v1/governance/siem/sinks", engine.handleListSIEMSinks)
	mux.HandleFunc("POST /api/v1/governance/siem/sinks", engine.handleCreateSIEMSink)
	mux.HandleFunc("PUT /api/v1/governance/siem/sinks/{id}", engine.handleUpdateSIEMSink)
	mux.HandleFunc("DELETE /api/v1/governance/siem/sinks/{id}", engine.handleDeleteSIEMSink)
	mux.HandleFunc("POST /api/v1/governance/siem/sinks/{id}/test", engine.handleTestSIEMSink)
	mux.HandleFunc("GET /api/v1/governance/siem/sinks/{id}/deliveries", engine.handleSIEMDeliveries)
	mux.HandleFunc("GET /api/v1/governance/support-bundle", engine.handleSupportBundle)
}

func decodeJSON(request *http.Request, output any) error {
	defer request.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(nil, request.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func actor(ctx context.Context) string {
	identity, _ := workspacectx.IdentityFrom(ctx)
	if identity.Principal == "" {
		return "anonymous"
	}
	return identity.Principal
}

func isDeploymentAdmin(request *http.Request) bool {
	identity, ok := workspacectx.IdentityFrom(request.Context())
	return !ok || identity.Principal == "" || identity.Role == "admin"
}

func canManageWorkspace(request *http.Request, store *db.Store) bool {
	identity, ok := workspacectx.IdentityFrom(request.Context())
	if !ok || identity.Principal == "" || identity.Role == "admin" {
		return true
	}
	var role string
	err := store.DB().QueryRowContext(request.Context(), store.Rebind(`SELECT role FROM workspace_members
		WHERE workspace=? AND username=?`), workspacectx.From(request.Context()), identity.Principal).Scan(&role)
	return err == nil && role == "admin"
}

func requireWorkspaceManager(w http.ResponseWriter, request *http.Request, store *db.Store) bool {
	if canManageWorkspace(request, store) {
		return true
	}
	writeAPIError(w, http.StatusForbidden, "workspace administrator role required")
	return false
}

func requireDeploymentAdmin(w http.ResponseWriter, request *http.Request) bool {
	if isDeploymentAdmin(request) {
		return true
	}
	writeAPIError(w, http.StatusForbidden, "deployment administrator role required")
	return false
}

func (e *Engine) handleStatus(w http.ResponseWriter, request *http.Request) {
	status, err := e.quotaStatus(request.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "governance status unavailable")
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (e *Engine) handleGetQuota(w http.ResponseWriter, request *http.Request) {
	quota, err := e.GetQuota(workspacectx.From(request.Context()))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "quota unavailable")
		return
	}
	writeJSON(w, http.StatusOK, quota)
}

func (e *Engine) handlePutQuota(w http.ResponseWriter, request *http.Request) {
	if !requireWorkspaceManager(w, request, e.store) {
		return
	}
	var input Quota
	if err := decodeJSON(request, &input); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	quota, err := e.PutQuota(request.Context(), input, actor(request.Context()))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, quota)
}

func (e *Engine) usageForRequest(request *http.Request) (UsageReport, error) {
	all := request.URL.Query().Get("workspace") == "*"
	if all && !isDeploymentAdmin(request) {
		return UsageReport{}, fmt.Errorf("deployment administrator role required for workspace=*")
	}
	return e.Usage(request.Context(), request.URL.Query().Get("from"), request.URL.Query().Get("to"), all)
}

func (e *Engine) handleUsage(w http.ResponseWriter, request *http.Request) {
	report, err := e.usageForRequest(request)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (e *Engine) handleUsageExport(w http.ResponseWriter, request *http.Request) {
	report, err := e.usageForRequest(request)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	format := strings.ToLower(strings.TrimSpace(request.URL.Query().Get("format")))
	if format == "" || format == "json" {
		w.Header().Set("Content-Disposition", `attachment; filename="nimbus-chargeback.json"`)
		writeJSON(w, http.StatusOK, report)
		return
	}
	if format != "csv" {
		writeAPIError(w, http.StatusBadRequest, "format must be json or csv")
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="nimbus-chargeback.csv"`)
	writer := csv.NewWriter(w)
	_ = writer.Write([]string{"kind", "workspace", "day", "provider", "service", "requests", "mutations", "errors", "request_bytes", "response_bytes", "latency_ms", "workspace_hours", "resource_hours", "storage_byte_hours", "estimated_avoided_cost_usd"})
	for _, row := range report.Rows {
		_ = writer.Write([]string{"usage", row.Workspace, row.Day, row.Provider, row.Service,
			strconv.FormatInt(row.Requests, 10), strconv.FormatInt(row.Mutations, 10), strconv.FormatInt(row.Errors, 10),
			strconv.FormatInt(row.RequestBytes, 10), strconv.FormatInt(row.ResponseBytes, 10), strconv.FormatInt(row.LatencyMS, 10), "", "", "", ""})
	}
	for _, row := range report.Chargeback {
		_ = writer.Write([]string{"chargeback", row.Workspace, "", "", "", strconv.FormatInt(row.Requests, 10),
			strconv.FormatInt(row.Mutations, 10), strconv.FormatInt(row.Errors, 10), "", "", "",
			fmt.Sprintf("%.6f", row.WorkspaceHours), fmt.Sprintf("%.6f", row.ResourceHours),
			fmt.Sprintf("%.3f", row.RegistryStorageByteHours), fmt.Sprintf("%.6f", row.EstimatedAvoidedCostUSD)})
	}
	writer.Flush()
}

func (e *Engine) handleListLocks(w http.ResponseWriter, request *http.Request) {
	locks, err := e.ListLocks(request.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "locks unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"locks": locks})
}

func (e *Engine) handleCreateLock(w http.ResponseWriter, request *http.Request) {
	var input lockInput
	if err := decodeJSON(request, &input); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if input.Owner == "" {
		input.Owner = actor(request.Context())
	}
	identity, authenticated := workspacectx.IdentityFrom(request.Context())
	if authenticated && identity.Principal != "" && input.Owner != identity.Principal && !canManageWorkspace(request, e.store) {
		writeAPIError(w, http.StatusForbidden, "only workspace administrators may create locks for another owner")
		return
	}
	lock, err := e.CreateLock(request.Context(), input)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, lock)
}

func (e *Engine) handleDeleteLock(w http.ResponseWriter, request *http.Request) {
	force := request.URL.Query().Get("force") == "true"
	if force && !requireDeploymentAdmin(w, request) {
		return
	}
	owner := strings.TrimSpace(request.Header.Get(LockOwnerHeader))
	if owner == "" {
		owner = actor(request.Context())
	}
	deleted, err := e.DeleteLock(request.Context(), request.PathValue("id"), owner, force)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "delete lock failed")
		return
	}
	if !deleted {
		writeAPIError(w, http.StatusConflict, "lock not found or owned by another caller")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (e *Engine) handleRetentionRuns(w http.ResponseWriter, request *http.Request) {
	runs, err := e.ListRetentionRuns(request.Context(), queryLimit(request, 100))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "retention runs unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (e *Engine) handleRunRetention(w http.ResponseWriter, request *http.Request) {
	if !requireWorkspaceManager(w, request, e.store) {
		return
	}
	run, err := e.RunRetention(request.Context(), actor(request.Context()))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "retention run failed")
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (e *Engine) handleListSIEMSinks(w http.ResponseWriter, request *http.Request) {
	if !requireDeploymentAdmin(w, request) {
		return
	}
	sinks, err := e.ListSIEMSinks(request.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "SIEM sinks unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sinks": sinks})
}

func (e *Engine) handleCreateSIEMSink(w http.ResponseWriter, request *http.Request) {
	if !requireDeploymentAdmin(w, request) {
		return
	}
	var input SIEMSinkInput
	if err := decodeJSON(request, &input); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	sink, err := e.CreateSIEMSink(request.Context(), input)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, sink)
}

func (e *Engine) handleUpdateSIEMSink(w http.ResponseWriter, request *http.Request) {
	if !requireDeploymentAdmin(w, request) {
		return
	}
	var input SIEMSinkInput
	if err := decodeJSON(request, &input); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	sink, err := e.UpdateSIEMSink(request.Context(), request.PathValue("id"), input)
	if err == sql.ErrNoRows {
		writeAPIError(w, http.StatusNotFound, "SIEM sink not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sink)
}

func (e *Engine) handleDeleteSIEMSink(w http.ResponseWriter, request *http.Request) {
	if !requireDeploymentAdmin(w, request) {
		return
	}
	deleted, err := e.DeleteSIEMSink(request.Context(), request.PathValue("id"))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "delete SIEM sink failed")
		return
	}
	if !deleted {
		writeAPIError(w, http.StatusNotFound, "SIEM sink not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (e *Engine) handleTestSIEMSink(w http.ResponseWriter, request *http.Request) {
	if !requireDeploymentAdmin(w, request) {
		return
	}
	status, err := e.TestSIEMSink(request.Context(), request.PathValue("id"))
	if err == sql.ErrNoRows {
		writeAPIError(w, http.StatusNotFound, "SIEM sink not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "delivered", "http_status": status})
}

func (e *Engine) handleSIEMDeliveries(w http.ResponseWriter, request *http.Request) {
	if !requireDeploymentAdmin(w, request) {
		return
	}
	deliveries, err := e.ListSIEMDeliveries(request.Context(), request.PathValue("id"), queryLimit(request, 100))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "SIEM deliveries unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deliveries": deliveries})
}

func (e *Engine) handleSupportBundle(w http.ResponseWriter, request *http.Request) {
	if !requireWorkspaceManager(w, request, e.store) {
		return
	}
	bundle, err := e.SupportBundle(request.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "support bundle generation failed")
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="nimbus-support-bundle.tar.gz"`)
	w.Header().Set("X-Nimbus-Redacted", "true")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(bundle)
}

func queryLimit(request *http.Request, fallback int) int {
	limit, err := strconv.Atoi(request.URL.Query().Get("limit"))
	if err != nil || limit < 1 || limit > 500 {
		return fallback
	}
	return limit
}
