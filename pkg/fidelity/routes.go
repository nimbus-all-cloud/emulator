package fidelity

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// RegisterRoutes mounts the workspace-scoped fidelity API. internal/app wraps
// this mux in the shared admin authentication, workspace, RBAC, and audit
// middleware before exposing it.
func RegisterRoutes(mux *http.ServeMux, engine *Engine) {
	mux.HandleFunc("GET /api/v1/fidelity/captures", engine.handleListCaptures)
	mux.HandleFunc("POST /api/v1/fidelity/captures", engine.handleCreateCapture)
	mux.HandleFunc("POST /api/v1/fidelity/captures/import", engine.handleImportCassette)
	mux.HandleFunc("GET /api/v1/fidelity/captures/{id}", engine.handleGetCapture)
	mux.HandleFunc("DELETE /api/v1/fidelity/captures/{id}", engine.handleDeleteCapture)
	mux.HandleFunc("POST /api/v1/fidelity/captures/{id}/stop", engine.handleStopCapture)
	mux.HandleFunc("GET /api/v1/fidelity/captures/{id}/interactions", engine.handleListInteractions)
	mux.HandleFunc("POST /api/v1/fidelity/captures/{id}/interactions", engine.handleAppendInteraction)
	mux.HandleFunc("GET /api/v1/fidelity/captures/{id}/export", engine.handleExportCassette)
	mux.HandleFunc("POST /api/v1/fidelity/captures/{id}/replay", engine.handleReplay)
	mux.HandleFunc("GET /api/v1/fidelity/replays", engine.handleListReplays)
	mux.HandleFunc("GET /api/v1/fidelity/replays/{id}", engine.handleGetReplay)
	mux.HandleFunc("GET /api/v1/fidelity/replays/{id}/diffs", engine.handleReplayDiffs)
	mux.HandleFunc("POST /api/v1/fidelity/replays/{id}/promote", engine.handlePromoteReplay)
	mux.HandleFunc("GET /api/v1/fidelity/fixtures", engine.handleListFixtures)
	mux.HandleFunc("GET /api/v1/fidelity/fixtures/{id}", engine.handleGetFixture)
	mux.HandleFunc("GET /api/v1/fidelity/fixtures/{id}/export", engine.handleExportFixture)
	mux.HandleFunc("DELETE /api/v1/fidelity/fixtures/{id}", engine.handleDeleteFixture)
	mux.HandleFunc("GET /api/v1/fidelity/replication/sources", engine.handleListSources)
	mux.HandleFunc("POST /api/v1/fidelity/replication/sources", engine.handleCreateSource)
	mux.HandleFunc("GET /api/v1/fidelity/replication/sources/{id}", engine.handleGetSource)
	mux.HandleFunc("PUT /api/v1/fidelity/replication/sources/{id}", engine.handleUpdateSource)
	mux.HandleFunc("DELETE /api/v1/fidelity/replication/sources/{id}", engine.handleDeleteSource)
	mux.HandleFunc("POST /api/v1/fidelity/replication/sources/{id}/sync", engine.handleSyncSource)
	mux.HandleFunc("POST /api/v1/fidelity/replication/sources/{id}/inventory", engine.handlePushInventory)
	mux.HandleFunc("GET /api/v1/fidelity/replication/sources/{id}/runs", engine.handleReplicationRuns)
}

func decodeFidelityJSON(w http.ResponseWriter, request *http.Request, maximum int64, output any) error {
	defer request.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, request.Body, maximum))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("invalid JSON: expected one object")
	}
	return nil
}

func writeFidelityJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeFidelityError(w http.ResponseWriter, status int, message string) {
	writeFidelityJSON(w, status, map[string]string{"error": message})
}

func fidelityLimit(request *http.Request) int {
	limit, _ := strconv.Atoi(request.URL.Query().Get("limit"))
	return limit
}

func fidelityWorkspaceManager(request *http.Request, store *db.Store) bool {
	identity, ok := workspacectx.IdentityFrom(request.Context())
	if !ok || identity.Principal == "" || identity.Role == "admin" {
		return true
	}
	var role string
	err := store.DB().QueryRowContext(request.Context(), store.Rebind(`SELECT role FROM workspace_members
		WHERE workspace=? AND username=?`), workspacectx.From(request.Context()), identity.Principal).Scan(&role)
	return err == nil && role == "admin"
}

func fidelityDeploymentAdmin(request *http.Request) bool {
	identity, ok := workspacectx.IdentityFrom(request.Context())
	return !ok || identity.Principal == "" || identity.Role == "admin"
}

func requireFidelityWorkspaceManager(w http.ResponseWriter, request *http.Request, store *db.Store) bool {
	if fidelityWorkspaceManager(request, store) {
		return true
	}
	writeFidelityError(w, http.StatusForbidden, "workspace administrator role required")
	return false
}

func requireFidelityDeploymentAdmin(w http.ResponseWriter, request *http.Request) bool {
	if fidelityDeploymentAdmin(request) {
		return true
	}
	writeFidelityError(w, http.StatusForbidden, "deployment administrator role required")
	return false
}

func fidelityNotFoundOrInternal(w http.ResponseWriter, err error, action string) {
	if errors.Is(err, sql.ErrNoRows) {
		writeFidelityError(w, http.StatusNotFound, "not found")
		return
	}
	writeFidelityError(w, http.StatusInternalServerError, action+" failed")
}

func (e *Engine) handleListCaptures(w http.ResponseWriter, request *http.Request) {
	items, err := e.ListCaptures(request.Context(), fidelityLimit(request))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "list captures")
		return
	}
	writeFidelityJSON(w, http.StatusOK, map[string]any{"captures": items})
}

func (e *Engine) handleCreateCapture(w http.ResponseWriter, request *http.Request) {
	var input CaptureInput
	if err := decodeFidelityJSON(w, request, 1<<20, &input); err != nil {
		writeFidelityError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.EqualFold(input.Source, "import") {
		writeFidelityError(w, http.StatusBadRequest, "import captures must use the cassette import endpoint")
		return
	}
	capture, err := e.CreateCapture(request.Context(), input)
	if err != nil {
		writeFidelityError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeFidelityJSON(w, http.StatusCreated, capture)
}

func (e *Engine) handleGetCapture(w http.ResponseWriter, request *http.Request) {
	capture, err := e.GetCapture(request.Context(), request.PathValue("id"))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "get capture")
		return
	}
	writeFidelityJSON(w, http.StatusOK, capture)
}

func (e *Engine) handleStopCapture(w http.ResponseWriter, request *http.Request) {
	capture, err := e.StopCapture(request.Context(), request.PathValue("id"))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "stop capture")
		return
	}
	writeFidelityJSON(w, http.StatusOK, capture)
}

func (e *Engine) handleDeleteCapture(w http.ResponseWriter, request *http.Request) {
	deleted, err := e.DeleteCapture(request.Context(), request.PathValue("id"))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "delete capture")
		return
	}
	if !deleted {
		writeFidelityError(w, http.StatusNotFound, "capture not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (e *Engine) handleListInteractions(w http.ResponseWriter, request *http.Request) {
	if _, err := e.GetCapture(request.Context(), request.PathValue("id")); err != nil {
		fidelityNotFoundOrInternal(w, err, "get capture")
		return
	}
	items, err := e.ListInteractions(request.Context(), request.PathValue("id"))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "list interactions")
		return
	}
	writeFidelityJSON(w, http.StatusOK, map[string]any{"interactions": items})
}

func (e *Engine) handleAppendInteraction(w http.ResponseWriter, request *http.Request) {
	var interaction Interaction
	if err := decodeFidelityJSON(w, request, 1<<20, &interaction); err != nil {
		writeFidelityError(w, http.StatusBadRequest, err.Error())
		return
	}
	interaction.Source = "external"
	created, err := e.AppendInteraction(request.Context(), request.PathValue("id"), interaction)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeFidelityError(w, http.StatusNotFound, "capture not found")
		} else {
			writeFidelityError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeFidelityJSON(w, http.StatusCreated, created)
}

func (e *Engine) handleExportCassette(w http.ResponseWriter, request *http.Request) {
	cassette, err := e.ExportCassette(request.Context(), request.PathValue("id"))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "export capture")
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="nimbus-`+request.PathValue("id")+`.json"`)
	writeFidelityJSON(w, http.StatusOK, cassette)
}

func (e *Engine) handleImportCassette(w http.ResponseWriter, request *http.Request) {
	var cassette Cassette
	if err := decodeFidelityJSON(w, request, 70<<20, &cassette); err != nil {
		writeFidelityError(w, http.StatusBadRequest, err.Error())
		return
	}
	capture, err := e.ImportCassette(request.Context(), cassette)
	if err != nil {
		writeFidelityError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeFidelityJSON(w, http.StatusCreated, capture)
}

func (e *Engine) handleReplay(w http.ResponseWriter, request *http.Request) {
	var input ReplayInput
	if request.Body != nil && request.ContentLength != 0 {
		if err := decodeFidelityJSON(w, request, 1<<20, &input); err != nil {
			writeFidelityError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if input.Isolated != nil && !*input.Isolated && !requireFidelityWorkspaceManager(w, request, e.store) {
		return
	}
	run, err := e.Replay(request.Context(), request.PathValue("id"), input)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeFidelityError(w, http.StatusNotFound, "capture not found")
		} else {
			writeFidelityError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeFidelityJSON(w, http.StatusCreated, run)
}

func (e *Engine) handleListReplays(w http.ResponseWriter, request *http.Request) {
	runs, err := e.ListReplayRuns(request.Context(), fidelityLimit(request))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "list replays")
		return
	}
	writeFidelityJSON(w, http.StatusOK, map[string]any{"replays": runs})
}

func (e *Engine) handleGetReplay(w http.ResponseWriter, request *http.Request) {
	run, err := e.GetReplayRun(request.Context(), request.PathValue("id"))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "get replay")
		return
	}
	writeFidelityJSON(w, http.StatusOK, run)
}

func (e *Engine) handleReplayDiffs(w http.ResponseWriter, request *http.Request) {
	if _, err := e.GetReplayRun(request.Context(), request.PathValue("id")); err != nil {
		fidelityNotFoundOrInternal(w, err, "get replay")
		return
	}
	diffs, err := e.ListReplayDiffs(request.Context(), request.PathValue("id"))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "list replay diffs")
		return
	}
	writeFidelityJSON(w, http.StatusOK, map[string]any{"diffs": diffs})
}

func (e *Engine) handlePromoteReplay(w http.ResponseWriter, request *http.Request) {
	if !requireFidelityWorkspaceManager(w, request, e.store) {
		return
	}
	var input FixtureInput
	if err := decodeFidelityJSON(w, request, 1<<20, &input); err != nil {
		writeFidelityError(w, http.StatusBadRequest, err.Error())
		return
	}
	fixture, err := e.PromoteReplay(request.Context(), request.PathValue("id"), input)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeFidelityError(w, http.StatusNotFound, "replay not found")
		} else {
			writeFidelityError(w, http.StatusUnprocessableEntity, err.Error())
		}
		return
	}
	writeFidelityJSON(w, http.StatusCreated, fixture)
}

func (e *Engine) handleListFixtures(w http.ResponseWriter, request *http.Request) {
	fixtures, err := e.ListFixtures(request.Context(), fidelityLimit(request))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "list fixtures")
		return
	}
	writeFidelityJSON(w, http.StatusOK, map[string]any{"fixtures": fixtures})
}

func (e *Engine) handleGetFixture(w http.ResponseWriter, request *http.Request) {
	fixture, err := e.GetFixture(request.Context(), request.PathValue("id"))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "get fixture")
		return
	}
	writeFidelityJSON(w, http.StatusOK, fixture)
}

func (e *Engine) handleExportFixture(w http.ResponseWriter, request *http.Request) {
	fixture, err := e.GetFixture(request.Context(), request.PathValue("id"))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "export fixture")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="nimbus-fixture-`+fixture.Name+`.json"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(fixture.Document)
}

func (e *Engine) handleDeleteFixture(w http.ResponseWriter, request *http.Request) {
	if !requireFidelityWorkspaceManager(w, request, e.store) {
		return
	}
	deleted, err := e.DeleteFixture(request.Context(), request.PathValue("id"))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "delete fixture")
		return
	}
	if !deleted {
		writeFidelityError(w, http.StatusNotFound, "fixture not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (e *Engine) handleListSources(w http.ResponseWriter, request *http.Request) {
	sources, err := e.ListSources(request.Context())
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "list replication sources")
		return
	}
	writeFidelityJSON(w, http.StatusOK, map[string]any{"sources": sources})
}

func (e *Engine) handleCreateSource(w http.ResponseWriter, request *http.Request) {
	if !requireFidelityWorkspaceManager(w, request, e.store) {
		return
	}
	var input ReplicationSourceInput
	if err := decodeFidelityJSON(w, request, 1<<20, &input); err != nil {
		writeFidelityError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.EqualFold(strings.TrimSpace(input.Mode), "pull") && !requireFidelityDeploymentAdmin(w, request) {
		return
	}
	source, err := e.CreateSource(request.Context(), input)
	if err != nil {
		writeFidelityError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeFidelityJSON(w, http.StatusCreated, source)
}

func (e *Engine) handleGetSource(w http.ResponseWriter, request *http.Request) {
	source, err := e.GetSource(request.Context(), request.PathValue("id"))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "get replication source")
		return
	}
	writeFidelityJSON(w, http.StatusOK, source)
}

func (e *Engine) handleUpdateSource(w http.ResponseWriter, request *http.Request) {
	if !requireFidelityWorkspaceManager(w, request, e.store) {
		return
	}
	current, err := e.GetSource(request.Context(), request.PathValue("id"))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "get replication source")
		return
	}
	var input ReplicationSourceInput
	if err := decodeFidelityJSON(w, request, 1<<20, &input); err != nil {
		writeFidelityError(w, http.StatusBadRequest, err.Error())
		return
	}
	if current.Mode == "pull" || strings.EqualFold(strings.TrimSpace(input.Mode), "pull") {
		if !requireFidelityDeploymentAdmin(w, request) {
			return
		}
	}
	source, err := e.UpdateSource(request.Context(), request.PathValue("id"), input)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeFidelityError(w, http.StatusNotFound, "replication source not found")
		} else {
			writeFidelityError(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	writeFidelityJSON(w, http.StatusOK, source)
}

func (e *Engine) handleDeleteSource(w http.ResponseWriter, request *http.Request) {
	if !requireFidelityWorkspaceManager(w, request, e.store) {
		return
	}
	source, err := e.GetSource(request.Context(), request.PathValue("id"))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "get replication source")
		return
	}
	if source.Mode == "pull" && !requireFidelityDeploymentAdmin(w, request) {
		return
	}
	deleted, err := e.DeleteSource(request.Context(), source.ID)
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "delete replication source")
		return
	}
	if !deleted {
		writeFidelityError(w, http.StatusNotFound, "replication source not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (e *Engine) handleSyncSource(w http.ResponseWriter, request *http.Request) {
	if !requireFidelityDeploymentAdmin(w, request) {
		return
	}
	run, err := e.PullSource(request.Context(), request.PathValue("id"))
	if err != nil {
		status := http.StatusUnprocessableEntity
		if errors.Is(err, sql.ErrNoRows) {
			status = http.StatusNotFound
		} else if errors.Is(err, ErrSourceBusy) {
			status = http.StatusConflict
		}
		writeFidelityJSON(w, status, map[string]any{"error": err.Error(), "run": run})
		return
	}
	writeFidelityJSON(w, http.StatusOK, run)
}

func (e *Engine) handlePushInventory(w http.ResponseWriter, request *http.Request) {
	var inventory Inventory
	if err := decodeFidelityJSON(w, request, maxInventoryBytes, &inventory); err != nil {
		writeFidelityError(w, http.StatusBadRequest, err.Error())
		return
	}
	run, err := e.PushInventory(request.Context(), request.PathValue("id"), inventory)
	if err != nil {
		status := http.StatusUnprocessableEntity
		if errors.Is(err, sql.ErrNoRows) {
			status = http.StatusNotFound
		} else if errors.Is(err, ErrSourceBusy) {
			status = http.StatusConflict
		}
		writeFidelityJSON(w, status, map[string]any{"error": err.Error(), "run": run})
		return
	}
	writeFidelityJSON(w, http.StatusOK, run)
}

func (e *Engine) handleReplicationRuns(w http.ResponseWriter, request *http.Request) {
	if _, err := e.GetSource(request.Context(), request.PathValue("id")); err != nil {
		fidelityNotFoundOrInternal(w, err, "get replication source")
		return
	}
	runs, err := e.ListReplicationRuns(request.Context(), request.PathValue("id"), fidelityLimit(request))
	if err != nil {
		fidelityNotFoundOrInternal(w, err, "list replication runs")
		return
	}
	writeFidelityJSON(w, http.StatusOK, map[string]any{"runs": runs})
}
