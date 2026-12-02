package governance

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type usageAggregate struct {
	Workspace, Day, Provider, Service                        string
	Requests, Mutations, Errors, RequestBytes, ResponseBytes int64
	LatencyMS                                                int64
}

func aggregateUsage(pending map[string]usageAggregate, sample usageSample) {
	day := time.Now().UTC().Format("2006-01-02")
	key := strings.Join([]string{sample.workspace, day, sample.provider, sample.service}, "\x00")
	value := pending[key]
	value.Workspace, value.Day, value.Provider, value.Service = sample.workspace, day, sample.provider, sample.service
	value.Requests++
	if sample.mutation {
		value.Mutations++
	}
	if sample.failed {
		value.Errors++
	}
	value.RequestBytes += sample.requestBytes
	value.ResponseBytes += sample.responseBytes
	value.LatencyMS += sample.latency.Milliseconds()
	pending[key] = value
}

func (e *Engine) persistUsage(pending map[string]usageAggregate) error {
	tx, err := e.store.DB().Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	query := e.store.Rebind(`INSERT INTO governance_usage_daily
		(workspace,day,provider,service,requests,mutations,errors,request_bytes,response_bytes,latency_ms,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(workspace,day,provider,service) DO UPDATE SET
		requests=governance_usage_daily.requests+excluded.requests,
		mutations=governance_usage_daily.mutations+excluded.mutations,
		errors=governance_usage_daily.errors+excluded.errors,
		request_bytes=governance_usage_daily.request_bytes+excluded.request_bytes,
		response_bytes=governance_usage_daily.response_bytes+excluded.response_bytes,
		latency_ms=governance_usage_daily.latency_ms+excluded.latency_ms,updated_at=excluded.updated_at`)
	for _, value := range pending {
		if _, err := tx.Exec(query, value.Workspace, value.Day, value.Provider, value.Service, value.Requests,
			value.Mutations, value.Errors, value.RequestBytes, value.ResponseBytes, value.LatencyMS, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type UsageRow struct {
	Workspace     string  `json:"workspace"`
	Day           string  `json:"day"`
	Provider      string  `json:"provider"`
	Service       string  `json:"service"`
	Requests      int64   `json:"requests"`
	Mutations     int64   `json:"mutations"`
	Errors        int64   `json:"errors"`
	RequestBytes  int64   `json:"request_bytes"`
	ResponseBytes int64   `json:"response_bytes"`
	LatencyMS     int64   `json:"latency_ms"`
	AverageMS     float64 `json:"average_latency_ms"`
}

type Chargeback struct {
	Workspace                string  `json:"workspace"`
	WorkspaceHours           float64 `json:"workspace_hours"`
	ResourceHours            float64 `json:"resource_hours"`
	RegistryStorageByteHours float64 `json:"registry_storage_byte_hours"`
	EstimatedAvoidedCostUSD  float64 `json:"estimated_avoided_cost_usd"`
	Requests                 int64   `json:"requests"`
	Mutations                int64   `json:"mutations"`
	Errors                   int64   `json:"errors"`
	TransferBytes            int64   `json:"transfer_bytes"`
}

type UsageReport struct {
	From       string       `json:"from"`
	To         string       `json:"to"`
	Generated  string       `json:"generated_at"`
	Rows       []UsageRow   `json:"rows"`
	Chargeback []Chargeback `json:"chargeback"`
}

func normalizeUsageRange(from, to string) (time.Time, time.Time, error) {
	now := time.Now().UTC()
	end := now
	start := now.AddDate(0, 0, -29)
	var err error
	if strings.TrimSpace(from) != "" {
		start, err = time.Parse("2006-01-02", from)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("from must be YYYY-MM-DD")
		}
	}
	if strings.TrimSpace(to) != "" {
		end, err = time.Parse("2006-01-02", to)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("to must be YYYY-MM-DD")
		}
		end = end.Add(24*time.Hour - time.Nanosecond)
	}
	if end.Before(start) {
		return time.Time{}, time.Time{}, fmt.Errorf("to must be on or after from")
	}
	if end.Sub(start) > 366*24*time.Hour {
		return time.Time{}, time.Time{}, fmt.Errorf("usage range cannot exceed 366 days")
	}
	if end.After(now) {
		end = now
	}
	return start.UTC(), end.UTC(), nil
}

// Usage returns metered calls and a workspace/resource-hour chargeback view.
// deploymentWide is restricted by the HTTP layer to deployment admins.
func (e *Engine) Usage(ctx context.Context, from, to string, deploymentWide bool) (UsageReport, error) {
	start, end, err := normalizeUsageRange(from, to)
	if err != nil {
		return UsageReport{}, err
	}
	workspace := workspacectx.From(ctx)
	query := `SELECT workspace,day,provider,service,requests,mutations,errors,request_bytes,response_bytes,latency_ms
		FROM governance_usage_daily WHERE day>=? AND day<=?`
	args := []any{start.Format("2006-01-02"), end.Format("2006-01-02")}
	if !deploymentWide {
		query += ` AND workspace=?`
		args = append(args, workspace)
	}
	query += ` ORDER BY day,workspace,provider,service`
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(query), args...)
	if err != nil {
		return UsageReport{}, err
	}
	defer rows.Close()
	report := UsageReport{From: start.Format(time.RFC3339), To: end.Format(time.RFC3339), Generated: time.Now().UTC().Format(time.RFC3339Nano), Rows: []UsageRow{}, Chargeback: []Chargeback{}}
	byWorkspace := map[string]*Chargeback{}
	for rows.Next() {
		var row UsageRow
		if err := rows.Scan(&row.Workspace, &row.Day, &row.Provider, &row.Service, &row.Requests,
			&row.Mutations, &row.Errors, &row.RequestBytes, &row.ResponseBytes, &row.LatencyMS); err != nil {
			return UsageReport{}, err
		}
		if row.Requests > 0 {
			row.AverageMS = float64(row.LatencyMS) / float64(row.Requests)
		}
		report.Rows = append(report.Rows, row)
		charge := byWorkspace[row.Workspace]
		if charge == nil {
			charge = &Chargeback{Workspace: row.Workspace}
			byWorkspace[row.Workspace] = charge
		}
		charge.Requests += row.Requests
		charge.Mutations += row.Mutations
		charge.Errors += row.Errors
		charge.TransferBytes += row.RequestBytes + row.ResponseBytes
	}
	if err := rows.Err(); err != nil {
		return UsageReport{}, err
	}
	if err := e.addWorkspaceHours(ctx, start, end, workspace, deploymentWide, byWorkspace); err != nil {
		return UsageReport{}, err
	}
	if err := e.addResourceHours(ctx, start, end, workspace, deploymentWide, byWorkspace); err != nil {
		return UsageReport{}, err
	}
	keys := make([]string, 0, len(byWorkspace))
	for name := range byWorkspace {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		report.Chargeback = append(report.Chargeback, *byWorkspace[name])
	}
	return report, nil
}

func (e *Engine) addWorkspaceHours(ctx context.Context, start, end time.Time, workspace string, all bool, out map[string]*Chargeback) error {
	query := `SELECT name,created_at FROM workspaces`
	args := []any{}
	if !all {
		query += ` WHERE name=?`
		args = append(args, workspace)
	}
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name, createdRaw string
		if err := rows.Scan(&name, &createdRaw); err != nil {
			return err
		}
		created, err := time.Parse(time.RFC3339Nano, createdRaw)
		if err != nil || created.Before(start) {
			created = start
		}
		if created.After(end) {
			continue
		}
		charge := out[name]
		if charge == nil {
			charge = &Chargeback{Workspace: name}
			out[name] = charge
		}
		charge.WorkspaceHours = end.Sub(created).Hours()
	}
	return rows.Err()
}

type resourceMeterState struct {
	active     bool
	last       time.Time
	cost       float64
	storage    int64
	resourceID string
	workspace  string
}

func (e *Engine) addResourceHours(ctx context.Context, start, end time.Time, workspace string, all bool, out map[string]*Chargeback) error {
	query := `SELECT workspace,resource_id,action,monthly_cost,storage_bytes,at FROM governance_resource_events WHERE at<=?`
	args := []any{end.Format(time.RFC3339Nano)}
	if !all {
		query += ` AND workspace=?`
		args = append(args, workspace)
	}
	query += ` ORDER BY workspace,resource_id,at,id`
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	states := map[string]*resourceMeterState{}
	applyInterval := func(state *resourceMeterState, until time.Time) {
		if !state.active || !until.After(state.last) {
			state.last = until
			return
		}
		from := state.last
		if from.Before(start) {
			from = start
		}
		if until.After(end) {
			until = end
		}
		if !until.After(from) {
			state.last = until
			return
		}
		hours := until.Sub(from).Hours()
		charge := out[state.workspace]
		if charge == nil {
			charge = &Chargeback{Workspace: state.workspace}
			out[state.workspace] = charge
		}
		charge.ResourceHours += hours
		charge.RegistryStorageByteHours += float64(state.storage) * hours
		charge.EstimatedAvoidedCostUSD += state.cost * hours / (365.25 * 24)
		state.last = until
	}
	for rows.Next() {
		var ws, id, action, atRaw string
		var monthly float64
		var storage int64
		if err := rows.Scan(&ws, &id, &action, &monthly, &storage, &atRaw); err != nil {
			return err
		}
		at, err := time.Parse(time.RFC3339Nano, atRaw)
		if err != nil {
			continue
		}
		key := ws + "\x00" + id
		state := states[key]
		if state == nil {
			state = &resourceMeterState{last: at, resourceID: id, workspace: ws}
			states[key] = state
		}
		applyInterval(state, at)
		switch action {
		case "delete":
			state.active = false
		default:
			state.active = true
			state.cost, state.storage = monthly, storage
		}
		state.last = at
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, state := range states {
		applyInterval(state, end)
	}
	return nil
}

func scanOptionalInt64(row *sql.Row) (int64, error) {
	var value int64
	err := row.Scan(&value)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return value, err
}
