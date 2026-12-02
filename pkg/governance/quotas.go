package governance

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// Quota uses zero for unlimited/retain-forever. Storage is the serialized
// generic registry footprint, not opaque provider object payload bytes.
type Quota struct {
	Workspace            string  `json:"workspace"`
	MaxResources         int     `json:"max_resources"`
	MaxRequestsPerMinute int64   `json:"max_requests_per_minute"`
	MaxMonthlyCost       float64 `json:"max_monthly_cost"`
	MaxStorageBytes      int64   `json:"max_storage_bytes"`
	AuditRetentionDays   int     `json:"audit_retention_days"`
	RequestRetentionDays int     `json:"request_retention_days"`
	UpdatedBy            string  `json:"updated_by,omitempty"`
	UpdatedAt            string  `json:"updated_at,omitempty"`
}

type QuotaError struct {
	Name, Limit, Current string
}

func (e *QuotaError) Error() string {
	return fmt.Sprintf("governance quota %s exceeded (limit %s, current %s)", e.Name, e.Limit, e.Current)
}

func validateQuota(quota Quota) error {
	if quota.MaxResources < 0 || quota.MaxResources > 1000000000 {
		return fmt.Errorf("max_resources must be between 0 and 1000000000")
	}
	if quota.MaxRequestsPerMinute < 0 || quota.MaxRequestsPerMinute > 1000000000 {
		return fmt.Errorf("max_requests_per_minute must be between 0 and 1000000000")
	}
	if quota.MaxMonthlyCost < 0 || quota.MaxMonthlyCost > 1000000000000 {
		return fmt.Errorf("max_monthly_cost must be between 0 and 1000000000000")
	}
	if quota.MaxStorageBytes < 0 {
		return fmt.Errorf("max_storage_bytes must be non-negative")
	}
	for name, days := range map[string]int{"audit_retention_days": quota.AuditRetentionDays, "request_retention_days": quota.RequestRetentionDays} {
		if days < 0 || days > 3650 {
			return fmt.Errorf("%s must be between 0 and 3650", name)
		}
	}
	return nil
}

func scanQuota(scanner interface{ Scan(...any) error }) (Quota, error) {
	var quota Quota
	err := scanner.Scan(&quota.Workspace, &quota.MaxResources, &quota.MaxRequestsPerMinute,
		&quota.MaxMonthlyCost, &quota.MaxStorageBytes, &quota.AuditRetentionDays,
		&quota.RequestRetentionDays, &quota.UpdatedBy, &quota.UpdatedAt)
	return quota, err
}

func (e *Engine) GetQuota(workspace string) (Quota, error) {
	quota, err := scanQuota(e.store.DB().QueryRow(e.store.Rebind(`SELECT workspace,max_resources,max_requests_per_minute,
		max_monthly_cost,max_storage_bytes,audit_retention_days,request_retention_days,updated_by,updated_at
		FROM governance_quotas WHERE workspace=?`), workspace))
	if err == sql.ErrNoRows {
		return Quota{Workspace: workspace}, nil
	}
	return quota, err
}

func (e *Engine) PutQuota(ctx context.Context, quota Quota, updatedBy string) (Quota, error) {
	quota.Workspace = workspacectx.From(ctx)
	if err := validateQuota(quota); err != nil {
		return Quota{}, err
	}
	quota.UpdatedBy = trimmed(updatedBy, 256)
	quota.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	_, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`INSERT INTO governance_quotas
		(workspace,max_resources,max_requests_per_minute,max_monthly_cost,max_storage_bytes,
		audit_retention_days,request_retention_days,updated_by,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?) ON CONFLICT(workspace) DO UPDATE SET
		max_resources=excluded.max_resources,max_requests_per_minute=excluded.max_requests_per_minute,
		max_monthly_cost=excluded.max_monthly_cost,max_storage_bytes=excluded.max_storage_bytes,
		audit_retention_days=excluded.audit_retention_days,request_retention_days=excluded.request_retention_days,
		updated_by=excluded.updated_by,updated_at=excluded.updated_at`),
		quota.Workspace, quota.MaxResources, quota.MaxRequestsPerMinute, quota.MaxMonthlyCost,
		quota.MaxStorageBytes, quota.AuditRetentionDays, quota.RequestRetentionDays, quota.UpdatedBy, quota.UpdatedAt)
	if err != nil {
		return Quota{}, err
	}
	e.quotaMu.Lock()
	e.quotas[quota.Workspace] = quota
	e.quotaMu.Unlock()
	if e.bus != nil {
		_ = e.bus.Publish(ctx, TopicConfig, map[string]string{"workspace": quota.Workspace})
	}
	return quota, nil
}

func (e *Engine) reloadQuotas() error {
	rows, err := e.store.DB().Query(`SELECT workspace,max_resources,max_requests_per_minute,
		max_monthly_cost,max_storage_bytes,audit_retention_days,request_retention_days,updated_by,updated_at
		FROM governance_quotas`)
	if err != nil {
		return err
	}
	defer rows.Close()
	quotas := map[string]Quota{}
	for rows.Next() {
		quota, err := scanQuota(rows)
		if err != nil {
			return err
		}
		quotas[quota.Workspace] = quota
	}
	if err := rows.Err(); err != nil {
		return err
	}
	e.quotaMu.Lock()
	e.quotas = quotas
	e.quotaMu.Unlock()
	return nil
}

func (e *Engine) cachedQuota(workspace string) Quota {
	e.quotaMu.RLock()
	quota, ok := e.quotas[workspace]
	e.quotaMu.RUnlock()
	if !ok {
		quota.Workspace = workspace
	}
	return quota
}

func (e *Engine) consumeRate(workspace string) error {
	quota := e.cachedQuota(workspace)
	if quota.MaxRequestsPerMinute == 0 {
		return nil
	}
	current := time.Now().UTC()
	window := current.Truncate(time.Minute).Format(time.RFC3339)
	var count int64
	err := e.store.DB().QueryRow(e.store.Rebind(`INSERT INTO governance_rate_windows
		(workspace,window_start,requests,updated_at) VALUES (?,?,1,?)
		ON CONFLICT(workspace,window_start) DO UPDATE SET requests=governance_rate_windows.requests+1,updated_at=excluded.updated_at
		RETURNING requests`), workspace, window, current.Format(time.RFC3339Nano)).Scan(&count)
	if err != nil {
		return fmt.Errorf("governance rate-limit state unavailable: %w", err)
	}
	if count > quota.MaxRequestsPerMinute {
		return &QuotaError{Name: "max_requests_per_minute", Limit: fmt.Sprint(quota.MaxRequestsPerMinute), Current: fmt.Sprint(count)}
	}
	return nil
}

func (e *Engine) quotaStatus(ctx context.Context) (map[string]any, error) {
	workspace := workspacectx.From(ctx)
	quota, err := e.GetQuota(workspace)
	if err != nil {
		return nil, err
	}
	var resources int
	var monthly float64
	var storage int64
	err = e.store.DB().QueryRowContext(ctx, e.store.Rebind(`SELECT COUNT(*),COALESCE(SUM(cost_monthly),0),
		COALESCE(SUM(LENGTH(id)+LENGTH(name)+LENGTH(attributes)),0) FROM resources WHERE workspace=?`), workspace).
		Scan(&resources, &monthly, &storage)
	if err != nil {
		return nil, err
	}
	window := time.Now().UTC().Truncate(time.Minute).Format(time.RFC3339)
	var requests int64
	err = e.store.DB().QueryRowContext(ctx, e.store.Rebind(`SELECT requests FROM governance_rate_windows WHERE workspace=? AND window_start=?`), workspace, window).Scan(&requests)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	return map[string]any{
		"quota":   quota,
		"current": map[string]any{"resources": resources, "monthly_cost": monthly, "storage_bytes": storage, "requests_this_minute": requests},
	}, nil
}

var _ db.ResourceAdmissionFunc = (*Engine)(nil).admitResource
