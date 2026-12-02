package terraform

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// maxStateBytes caps the import request body (10 MiB).
const maxStateBytes = 10 << 20

// RegisterRoutes mounts the terraform import/export endpoints
// (SPEC §8.4). Intended to be called from cmd/server:
//
//	terraform.RegisterRoutes(mux, store, logger)
func RegisterRoutes(mux *http.ServeMux, st *db.Store, loggers ...*slog.Logger) {
	logger := slog.Default()
	if len(loggers) > 0 && loggers[0] != nil {
		logger = loggers[0]
	}
	mux.HandleFunc("POST /api/v1/terraform/validate", validateHandler(logger))
	mux.HandleFunc("POST /api/v1/terraform/plan-graph", planGraphHandler(logger))
	mux.HandleFunc("POST /api/v1/terraform/import", importHandler(st, logger))
	mux.HandleFunc("GET /api/v1/terraform/export", exportHandler(st))
}

func planGraphHandler(logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, maxStateBytes+1))
		if err != nil {
			logger.WarnContext(r.Context(), "terraform plan-graph request rejected", "reason", "read body", "error", err)
			writeError(w, http.StatusBadRequest, "read plan body: "+err.Error())
			return
		}
		if len(body) > maxStateBytes {
			logger.WarnContext(r.Context(), "terraform plan-graph request rejected", "reason", "plan file too large", "bytes", len(body))
			writeError(w, http.StatusRequestEntityTooLarge, "plan file too large")
			return
		}
		graph, err := ParsePlanGraph(body)
		if err != nil {
			logger.WarnContext(r.Context(), "terraform plan-graph request rejected", "reason", "invalid plan JSON", "error", err)
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		logger.InfoContext(r.Context(), "terraform plan-graph parsed successfully",
			"workspace", workspacectx.From(r.Context()),
			"total_nodes", graph.Summary.Total,
			"edges", graph.Summary.Edges,
			"creates", graph.Summary.Create,
			"updates", graph.Summary.Update,
			"deletes", graph.Summary.Delete,
		)
		writeJSON(w, http.StatusOK, graph)
	}
}

func validateHandler(logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		state, size, ok := readStateRequest(w, r, logger, "validation")
		if !ok {
			return
		}
		result := ValidateState(state)
		logger.InfoContext(r.Context(), "terraform state validation completed",
			"workspace", workspacectx.From(r.Context()),
			"bytes", size,
			"resources", result.Total,
			"supported", result.Supported,
			"unsupported", result.Unsupported,
			"ignored", result.Ignored,
			"importable_instances", result.ImportableInstances,
		)
		writeJSON(w, http.StatusOK, result)
	}
}

func importHandler(st *db.Store, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		state, size, ok := readStateRequest(w, r, logger, "import")
		if !ok {
			return
		}
		validation := ValidateState(state)
		workspace := workspacectx.From(r.Context())
		logger.InfoContext(r.Context(), "terraform state import started",
			"workspace", workspace,
			"bytes", size,
			"resources", validation.Total,
			"supported", validation.Supported,
			"unsupported", validation.Unsupported,
			"ignored", validation.Ignored,
			"importable_instances", validation.ImportableInstances,
		)
		result, err := ImportContext(r.Context(), st, state)
		if err != nil {
			logger.ErrorContext(r.Context(), "terraform state import failed",
				"workspace", workspace,
				"imported", result.Imported,
				"skipped", len(result.Skipped),
				"ignored", result.Ignored,
				"error", err,
			)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error(), "result": result})
			return
		}
		for _, skipped := range result.Skipped {
			logger.WarnContext(r.Context(), "terraform state resource skipped",
				"workspace", workspace,
				"address", skipped.Address,
				"provider", skipped.Provider,
				"type", skipped.Type,
				"instances", skipped.Instances,
				"reason", skipped.Reason,
			)
		}
		logger.InfoContext(r.Context(), "terraform state import completed",
			"workspace", workspace,
			"imported", result.Imported,
			"skipped", len(result.Skipped),
			"ignored", result.Ignored,
		)
		writeJSON(w, http.StatusOK, result)
	}
}

func readStateRequest(w http.ResponseWriter, r *http.Request, logger *slog.Logger, operation string) (*State, int, bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxStateBytes+1))
	if err != nil {
		logger.WarnContext(r.Context(), "terraform state request rejected",
			"operation", operation,
			"workspace", workspacectx.From(r.Context()),
			"reason", "read body",
			"error", err,
		)
		writeError(w, http.StatusBadRequest, "read state body: "+err.Error())
		return nil, 0, false
	}
	if len(body) > maxStateBytes {
		logger.WarnContext(r.Context(), "terraform state request rejected",
			"operation", operation,
			"workspace", workspacectx.From(r.Context()),
			"reason", "state file too large",
			"bytes", len(body),
		)
		writeError(w, http.StatusRequestEntityTooLarge, "state file too large")
		return nil, len(body), false
	}
	state, err := ParseState(body)
	if err != nil {
		logger.WarnContext(r.Context(), "terraform state request rejected",
			"operation", operation,
			"workspace", workspacectx.From(r.Context()),
			"reason", "invalid state JSON",
			"bytes", len(body),
			"error", err,
		)
		writeError(w, http.StatusBadRequest, err.Error())
		return nil, len(body), false
	}
	return state, len(body), true
}

func exportHandler(st *db.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		state, err := ExportContext(r.Context(), st)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		data, err := json.MarshalIndent(state, "", "  ")
		if err != nil {
			writeError(w, http.StatusInternalServerError, "marshal state: "+err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="nimbus.tfstate"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
