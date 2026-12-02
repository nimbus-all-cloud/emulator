package governance

import (
	"context"
	"fmt"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type RetentionRun struct {
	ID              int64  `json:"id"`
	Workspace       string `json:"workspace"`
	AuditDeleted    int64  `json:"audit_deleted"`
	RequestsDeleted int64  `json:"requests_deleted"`
	RunBy           string `json:"run_by"`
	StartedAt       string `json:"started_at"`
	CompletedAt     string `json:"completed_at"`
}

// RunRetention applies the configured workspace policy in one transaction.
// Zero days means retain forever. Security retention always uses wall time.
func (e *Engine) RunRetention(ctx context.Context, actor string) (RetentionRun, error) {
	workspace := workspacectx.From(ctx)
	quota, err := e.GetQuota(workspace)
	if err != nil {
		return RetentionRun{}, err
	}
	started := time.Now().UTC()
	run := RetentionRun{Workspace: workspace, RunBy: trimmed(actor, 256), StartedAt: started.Format(time.RFC3339Nano)}
	tx, err := e.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return RetentionRun{}, err
	}
	defer tx.Rollback()
	if quota.AuditRetentionDays > 0 {
		cutoff := started.AddDate(0, 0, -quota.AuditRetentionDays).Format(time.RFC3339Nano)
		result, err := tx.ExecContext(ctx, e.store.Rebind(`DELETE FROM audit_logs WHERE workspace=? AND ts<?`), workspace, cutoff)
		if err != nil {
			return RetentionRun{}, fmt.Errorf("delete retained audit logs: %w", err)
		}
		run.AuditDeleted, _ = result.RowsAffected()
	}
	if quota.RequestRetentionDays > 0 {
		cutoff := started.AddDate(0, 0, -quota.RequestRetentionDays).Format(time.RFC3339Nano)
		result, err := tx.ExecContext(ctx, e.store.Rebind(`DELETE FROM api_requests WHERE workspace=? AND ts<?`), workspace, cutoff)
		if err != nil {
			return RetentionRun{}, fmt.Errorf("delete retained request logs: %w", err)
		}
		run.RequestsDeleted, _ = result.RowsAffected()
	}
	run.CompletedAt = time.Now().UTC().Format(time.RFC3339Nano)
	err = tx.QueryRowContext(ctx, e.store.Rebind(`INSERT INTO governance_retention_runs
		(workspace,audit_deleted,requests_deleted,run_by,started_at,completed_at)
		VALUES (?,?,?,?,?,?) RETURNING id`), workspace, run.AuditDeleted, run.RequestsDeleted,
		run.RunBy, run.StartedAt, run.CompletedAt).Scan(&run.ID)
	if err != nil {
		return RetentionRun{}, fmt.Errorf("record retention run: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return RetentionRun{}, err
	}
	return run, nil
}

func (e *Engine) ListRetentionRuns(ctx context.Context, limit int) ([]RetentionRun, error) {
	if limit < 1 || limit > 500 {
		limit = 100
	}
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT id,workspace,audit_deleted,requests_deleted,
		run_by,started_at,completed_at FROM governance_retention_runs WHERE workspace=? ORDER BY id DESC LIMIT ?`),
		workspacectx.From(ctx), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := []RetentionRun{}
	for rows.Next() {
		var run RetentionRun
		if err := rows.Scan(&run.ID, &run.Workspace, &run.AuditDeleted, &run.RequestsDeleted,
			&run.RunBy, &run.StartedAt, &run.CompletedAt); err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

func (e *Engine) runAllRetention(actor string) error {
	rows, err := e.store.DB().Query(`SELECT workspace FROM governance_quotas WHERE audit_retention_days>0 OR request_retention_days>0`)
	if err != nil {
		return err
	}
	var workspaces []string
	for rows.Next() {
		var workspace string
		if err := rows.Scan(&workspace); err != nil {
			rows.Close()
			return err
		}
		workspaces = append(workspaces, workspace)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, workspace := range workspaces {
		if _, err := e.RunRetention(workspacectx.With(context.Background(), workspace), actor); err != nil {
			return err
		}
	}
	return nil
}
