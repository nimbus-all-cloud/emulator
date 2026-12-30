package marketplace

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/featuregate"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

var ErrComparisonNotFound = errors.New("marketplace comparison not found")

type ComparisonReport struct {
	ID          string                `json:"id"`
	Status      string                `json:"status"`
	Module      ModuleSummary         `json:"module"`
	StartedAt   string                `json:"started_at"`
	FinishedAt  string                `json:"finished_at"`
	Results     ComparisonResults     `json:"results"`
	Differences ComparisonDifferences `json:"differences"`
}

type ComparisonResults struct {
	OpenTofu  ValidationReport `json:"opentofu"`
	Terraform ValidationReport `json:"terraform"`
}

type ComparisonDifferences struct {
	Status        bool `json:"status"`
	Plan          bool `json:"plan"`
	Compatibility bool `json:"compatibility"`
}

func comparisonID() string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return "cmp_" + hex.EncodeToString(raw[:])
	}
	return fmt.Sprintf("cmp_%d", time.Now().UnixNano())
}

func (s *Service) compareModule(w http.ResponseWriter, r *http.Request) {
	if !s.comparisonsEnabled() {
		writeComparisonError(w, http.StatusForbidden, "feature_disabled", "Marketplace engine comparisons are disabled.", nil)
		return
	}
	var input validationRequest
	if err := decodeRequestJSON(w, r, &input); err != nil {
		writeComparisonError(w, http.StatusBadRequest, "invalid_request", "Invalid comparison request.", map[string]any{"reason": err.Error()})
		return
	}
	if input.Engine != "" {
		writeComparisonError(w, http.StatusBadRequest, "invalid_request", "Comparison engines are fixed to OpenTofu and Terraform.", nil)
		return
	}
	detail, failure := s.resolveValidationInput(r.Context(), &input)
	if failure != nil {
		s.writeComparisonFailure(w, failure)
		return
	}
	started := time.Now().UTC()
	opentofu := s.validator.Validate(r.Context(), detail, input.Variables, EngineOpenTofu)
	terraform := s.validator.Validate(r.Context(), detail, input.Variables, EngineTerraform)
	report := ComparisonReport{
		ID: comparisonID(), Module: detail.ModuleSummary,
		StartedAt:   started.Format(time.RFC3339Nano),
		Results:     ComparisonResults{OpenTofu: opentofu, Terraform: terraform},
		Differences: compareValidationReports(opentofu, terraform),
	}
	if opentofu.Status == "failed" || terraform.Status == "failed" {
		report.Status = "failed"
	} else if opentofu.Status == "passed" && terraform.Status == "passed" && !report.Differences.Status && !report.Differences.Plan && !report.Differences.Compatibility {
		report.Status = "matched"
	} else {
		report.Status = "different"
	}
	report.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := s.saveComparison(r.Context(), report); err != nil {
		s.logger.ErrorContext(r.Context(), "marketplace comparison evidence was not persisted", "comparison_id", report.ID, "err", err)
		writeComparisonError(w, http.StatusInternalServerError, "persistence_failed", "Comparison completed but its report could not be persisted.", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"comparison": report})
}

func (s *Service) comparisonEvidence(w http.ResponseWriter, r *http.Request) {
	if !s.comparisonsEnabled() {
		writeComparisonError(w, http.StatusForbidden, "feature_disabled", "Marketplace engine comparisons are disabled.", nil)
		return
	}
	report, err := s.getComparison(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrComparisonNotFound) {
		writeComparisonError(w, http.StatusNotFound, "comparison_not_found", err.Error(), nil)
		return
	}
	if err != nil {
		writeComparisonError(w, http.StatusInternalServerError, "comparison_read_failed", "Could not retrieve the comparison report.", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"comparison": report})
}

func (s *Service) comparisonsEnabled() bool {
	return s.features != nil && s.features.Enabled(featuregate.MarketplaceComparisons)
}

func (s *Service) writeComparisonFailure(w http.ResponseWriter, failure *validationFailure) {
	status := failure.status
	if failure.registry {
		status = registryErrorStatus(failure.err)
	}
	details := map[string]any(nil)
	message := "Comparison request was rejected."
	if failure.payload != nil {
		details = failure.payload
		if text, ok := failure.payload["error"].(string); ok {
			message = text
		}
		delete(details, "error")
	} else if failure.err != nil {
		message = failure.err.Error()
	}
	writeComparisonError(w, status, "invalid_request", message, details)
}

func writeComparisonError(w http.ResponseWriter, status int, code, message string, details map[string]any) {
	writeJSON(w, status, map[string]any{"error": map[string]any{
		"code": code, "message": message, "details": details,
	}})
}

func compareValidationReports(opentofu, terraform ValidationReport) ComparisonDifferences {
	return ComparisonDifferences{
		Status:        opentofu.Status != terraform.Status,
		Plan:          opentofu.Plan != terraform.Plan,
		Compatibility: !reflect.DeepEqual(normalizeCompatibility(opentofu.Compatibility), normalizeCompatibility(terraform.Compatibility)),
	}
}

func normalizeCompatibility(compatibility Compatibility) Compatibility {
	compatibility.Basis = ""
	resources := append([]AnalyzedResource(nil), compatibility.Resources...)
	for index := range resources {
		resources[index].Monthly = 0
		resources[index].CostNotes = ""
	}
	sort.Slice(resources, func(i, j int) bool {
		if resources[i].Address != resources[j].Address {
			return resources[i].Address < resources[j].Address
		}
		if resources[i].Type != resources[j].Type {
			return resources[i].Type < resources[j].Type
		}
		return resources[i].Name < resources[j].Name
	})
	compatibility.Resources = resources
	return compatibility
}

func (s *Service) saveComparison(ctx context.Context, report ComparisonReport) error {
	if s.store == nil {
		return nil
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("encode marketplace comparison: %w", err)
	}
	if len(encoded) > 4<<20 {
		return errors.New("marketplace comparison exceeds 4 MiB")
	}
	_, err = s.store.DB().ExecContext(ctx, s.store.Rebind(`INSERT INTO marketplace_comparisons
		(workspace,id,module_address,module_version,status,started_at,finished_at,report_json)
		VALUES (?,?,?,?,?,?,?,?)`), workspacectx.From(ctx), report.ID, report.Module.Address,
		report.Module.Version, report.Status, report.StartedAt, report.FinishedAt, string(encoded))
	if err != nil {
		return fmt.Errorf("store marketplace comparison: %w", err)
	}
	retention := s.historyRetention
	if retention < minimumHistoryRetention {
		retention = defaultHistoryRetention
	}
	cutoff := time.Now().UTC().Add(-retention).Format(time.RFC3339Nano)
	if _, err := s.store.DB().ExecContext(ctx, s.store.Rebind(`DELETE FROM marketplace_comparisons
		WHERE workspace=? AND finished_at < ?`), workspacectx.From(ctx), cutoff); err != nil {
		s.logger.WarnContext(ctx, "marketplace comparison retention cleanup failed", "err", err)
	}
	return nil
}

func (s *Service) getComparison(ctx context.Context, id string) (ComparisonReport, error) {
	if s.store == nil || !strings.HasPrefix(id, "cmp_") || len(id) > 64 {
		return ComparisonReport{}, ErrComparisonNotFound
	}
	var raw string
	err := s.store.DB().QueryRowContext(ctx, s.store.Rebind(`SELECT report_json
		FROM marketplace_comparisons WHERE workspace=? AND id=?`), workspacectx.From(ctx), id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ComparisonReport{}, ErrComparisonNotFound
	}
	if err != nil {
		return ComparisonReport{}, fmt.Errorf("get marketplace comparison: %w", err)
	}
	var report ComparisonReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		return ComparisonReport{}, fmt.Errorf("decode marketplace comparison: %w", err)
	}
	return report, nil
}

func comparisonMigrations() db.Migration {
	return db.Migration{
		Name: "marketplace/002_comparison_reports",
		SQL: `
CREATE TABLE IF NOT EXISTS marketplace_comparisons (
  workspace TEXT NOT NULL,
  id TEXT NOT NULL,
  module_address TEXT NOT NULL,
  module_version TEXT NOT NULL,
  status TEXT NOT NULL,
  started_at TEXT NOT NULL,
  finished_at TEXT NOT NULL,
  report_json TEXT NOT NULL,
  PRIMARY KEY (workspace,id),
  FOREIGN KEY (workspace) REFERENCES workspaces(name) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_marketplace_comparisons_started
  ON marketplace_comparisons(workspace,started_at);`,
	}
}
