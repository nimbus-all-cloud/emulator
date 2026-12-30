package marketplace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

var ErrValidationNotFound = errors.New("marketplace validation not found")

const (
	defaultHistoryRetention = 90 * 24 * time.Hour
	minimumHistoryRetention = 24 * time.Hour
)

func parseHistoryRetention(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultHistoryRetention, nil
	}
	retention, err := time.ParseDuration(raw)
	if err != nil || retention < minimumHistoryRetention {
		return 0, fmt.Errorf("NIMBUS_MARKETPLACE_HISTORY_RETENTION must be a duration of at least %s", minimumHistoryRetention)
	}
	return retention, nil
}

// Migrations stores only redacted validation evidence. Module inputs and plan
// attributes never enter this table.
func Migrations() []db.Migration {
	return []db.Migration{{
		Name: "marketplace/001_validation_history",
		SQL: `
CREATE TABLE IF NOT EXISTS marketplace_validations (
  workspace TEXT NOT NULL,
  id TEXT NOT NULL,
  module_address TEXT NOT NULL,
  module_version TEXT NOT NULL,
  module_digest TEXT NOT NULL DEFAULT '',
  digest_algorithm TEXT NOT NULL DEFAULT '',
  engine TEXT NOT NULL,
  engine_version TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  compatibility_pct REAL NOT NULL DEFAULT 0,
  planned_resources INTEGER NOT NULL DEFAULT 0,
  monthly_usd REAL NOT NULL DEFAULT 0,
  started_at TEXT NOT NULL,
  finished_at TEXT NOT NULL,
  report_json TEXT NOT NULL,
  PRIMARY KEY (workspace,id),
  FOREIGN KEY (workspace) REFERENCES workspaces(name) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_marketplace_validations_module
  ON marketplace_validations(workspace,module_address,started_at);
CREATE INDEX IF NOT EXISTS idx_marketplace_validations_started
  ON marketplace_validations(workspace,started_at);`,
	}, comparisonMigrations()}
}

type ValidationHistoryItem struct {
	ID                     string  `json:"id"`
	ModuleAddress          string  `json:"module_address"`
	ModuleVersion          string  `json:"module_version"`
	ModuleDigest           string  `json:"module_digest,omitempty"`
	DigestAlgorithm        string  `json:"digest_algorithm,omitempty"`
	ExecutionEngine        string  `json:"execution_engine"`
	ExecutionEngineVersion string  `json:"execution_engine_version,omitempty"`
	Status                 string  `json:"status"`
	CompatibilityPercent   float64 `json:"compatibility_percentage"`
	PlannedResources       int     `json:"planned_resources"`
	MonthlyUSD             float64 `json:"monthly_usd"`
	StartedAt              string  `json:"started_at"`
	FinishedAt             string  `json:"finished_at"`
}

func (s *Service) saveValidation(ctx context.Context, report ValidationReport) error {
	if s.store == nil {
		return nil
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		return fmt.Errorf("encode marketplace validation evidence: %w", err)
	}
	if len(encoded) > 2<<20 {
		return errors.New("marketplace validation evidence exceeds 2 MiB")
	}
	_, err = s.store.DB().ExecContext(ctx, s.store.Rebind(`INSERT INTO marketplace_validations
		(workspace,id,module_address,module_version,module_digest,digest_algorithm,engine,
		 engine_version,status,compatibility_pct,planned_resources,monthly_usd,started_at,
		 finished_at,report_json) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`),
		workspacectx.From(ctx), report.ID, report.Module.Address, report.Module.Version,
		report.ModuleDigest, report.DigestAlgorithm, report.ExecutionEngine,
		report.ExecutionEngineVersion, report.Status, report.Compatibility.Percentage,
		report.Plan.Resources, report.Cost.TotalMonthly, report.StartedAt, report.FinishedAt,
		string(encoded))
	if err != nil {
		return fmt.Errorf("store marketplace validation evidence: %w", err)
	}
	s.pruneValidationHistory(ctx)
	return nil
}

func (s *Service) pruneValidationHistory(ctx context.Context) {
	retention := s.historyRetention
	if retention < minimumHistoryRetention {
		retention = defaultHistoryRetention
	}
	cutoff := time.Now().UTC().Add(-retention).Format(time.RFC3339Nano)
	if _, err := s.store.DB().ExecContext(ctx, s.store.Rebind(`DELETE FROM marketplace_validations
		WHERE workspace=? AND finished_at < ?`), workspacectx.From(ctx), cutoff); err != nil {
		s.logger.WarnContext(ctx, "marketplace validation retention cleanup failed", "err", err)
	}
}

func (s *Service) listValidationHistory(ctx context.Context, module string, limit int) ([]ValidationHistoryItem, error) {
	if s.store == nil {
		return []ValidationHistoryItem{}, nil
	}
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	query := `SELECT id,module_address,module_version,module_digest,digest_algorithm,engine,
		engine_version,status,compatibility_pct,planned_resources,monthly_usd,started_at,finished_at
		FROM marketplace_validations WHERE workspace=?`
	args := []any{workspacectx.From(ctx)}
	if module = strings.TrimSpace(module); module != "" {
		if len(module) > 386 {
			return nil, ErrInvalidAddress
		}
		query += ` AND module_address=?`
		args = append(args, module)
	}
	query += ` ORDER BY started_at DESC LIMIT ` + strconv.Itoa(limit)
	rows, err := s.store.DB().QueryContext(ctx, s.store.Rebind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("list marketplace validation history: %w", err)
	}
	defer rows.Close()
	items := []ValidationHistoryItem{}
	for rows.Next() {
		var item ValidationHistoryItem
		if err := rows.Scan(&item.ID, &item.ModuleAddress, &item.ModuleVersion,
			&item.ModuleDigest, &item.DigestAlgorithm, &item.ExecutionEngine,
			&item.ExecutionEngineVersion, &item.Status, &item.CompatibilityPercent,
			&item.PlannedResources, &item.MonthlyUSD, &item.StartedAt, &item.FinishedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) getValidation(ctx context.Context, id string) (ValidationReport, error) {
	if s.store == nil || !strings.HasPrefix(id, "mkt_") || len(id) > 64 {
		return ValidationReport{}, ErrValidationNotFound
	}
	var raw string
	err := s.store.DB().QueryRowContext(ctx, s.store.Rebind(`SELECT report_json
		FROM marketplace_validations WHERE workspace=? AND id=?`), workspacectx.From(ctx), id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ValidationReport{}, ErrValidationNotFound
	}
	if err != nil {
		return ValidationReport{}, fmt.Errorf("get marketplace validation evidence: %w", err)
	}
	var report ValidationReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		return ValidationReport{}, fmt.Errorf("decode marketplace validation evidence: %w", err)
	}
	return report, nil
}
