package fidelity

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

var (
	ErrSourceBusy           = errors.New("replication source is already syncing")
	authorizationEnvPattern = regexp.MustCompile(`^NIMBUS_REPLICATION_AUTH_[A-Z0-9_]+$`)
)

const sourceColumns = `id,workspace,name,provider,mode,url,authorization_env,interval_seconds,prune,
	conflict_policy,enabled,attempts,next_sync_at,last_error,last_status,last_synced_at,created_by,created_at,updated_at`

func validateReplicationURL(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("url must be an absolute HTTP(S) URL")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("url must not contain user information")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("url must not contain a query string or fragment")
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	loopback := host == "localhost"
	if address := net.ParseIP(host); address != nil {
		loopback = address.IsLoopback()
		if !loopback && (address.IsUnspecified() || address.IsMulticast() || specialPurposeReplicationIP(address)) {
			return "", fmt.Errorf("private, link-local, and special-purpose replication targets are denied")
		}
		if !loopback && privateReplicationIP(address) && os.Getenv("NIMBUS_REPLICATION_ALLOW_PRIVATE") != "1" {
			return "", fmt.Errorf("private, link-local, and special-purpose replication targets are denied")
		}
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && loopback) {
		return "", fmt.Errorf("url must use HTTPS except for loopback targets")
	}
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	return parsed.String(), nil
}

func validateSourceInput(input *ReplicationSourceInput, existing *ReplicationSource) error {
	input.Name = trim(input.Name, 128)
	input.Provider = strings.ToLower(trim(input.Provider, 16))
	input.Mode = strings.ToLower(trim(input.Mode, 16))
	input.AuthorizationEnv = strings.TrimSpace(input.AuthorizationEnv)
	input.ConflictPolicy = strings.ToLower(trim(input.ConflictPolicy, 16))
	if input.Name == "" {
		return fmt.Errorf("name is required")
	}
	if input.Provider != "" && input.Provider != "aws" && input.Provider != "azure" && input.Provider != "gcp" {
		return fmt.Errorf("provider must be aws, azure, gcp, or empty")
	}
	if input.Mode == "" {
		input.Mode = "push"
	}
	if input.Mode != "push" && input.Mode != "pull" {
		return fmt.Errorf("mode must be push or pull")
	}
	if input.ConflictPolicy == "" {
		input.ConflictPolicy = "skip"
	}
	if input.ConflictPolicy != "skip" && input.ConflictPolicy != "overwrite" {
		return fmt.Errorf("conflict_policy must be skip or overwrite")
	}
	if input.Mode == "push" {
		if strings.TrimSpace(input.URL) != "" || input.AuthorizationEnv != "" || input.IntervalSeconds != 0 {
			return fmt.Errorf("push sources do not accept url, authorization_env, or interval_seconds")
		}
		input.URL = ""
		input.AuthorizationEnv = ""
		input.IntervalSeconds = 0
	} else {
		var err error
		if input.URL, err = validateReplicationURL(input.URL); err != nil {
			return err
		}
		if input.AuthorizationEnv != "" && !authorizationEnvPattern.MatchString(input.AuthorizationEnv) {
			return fmt.Errorf("authorization_env must match NIMBUS_REPLICATION_AUTH_[A-Z0-9_]+")
		}
		if input.IntervalSeconds == 0 {
			input.IntervalSeconds = 300
		}
		if input.IntervalSeconds < 60 || input.IntervalSeconds > 86400 {
			return fmt.Errorf("interval_seconds must be between 60 and 86400")
		}
	}
	if input.Enabled == nil {
		enabled := true
		if existing != nil {
			enabled = existing.Enabled
		}
		input.Enabled = &enabled
	}
	return nil
}

func scanSource(scanner interface{ Scan(...any) error }, revealAuthorizationEnv bool) (ReplicationSource, error) {
	var source ReplicationSource
	var authorizationEnv string
	var prune, enabled int
	err := scanner.Scan(&source.ID, &source.Workspace, &source.Name, &source.Provider, &source.Mode,
		&source.URL, &authorizationEnv, &source.IntervalSeconds, &prune, &source.ConflictPolicy,
		&enabled, &source.Attempts, &source.NextSyncAt, &source.LastError, &source.LastStatus,
		&source.LastSyncedAt, &source.CreatedBy, &source.CreatedAt, &source.UpdatedAt)
	if err != nil {
		return ReplicationSource{}, err
	}
	source.Prune, source.Enabled = prune != 0, enabled != 0
	if authorizationEnv != "" {
		_, source.AuthorizationConfigured = os.LookupEnv(authorizationEnv)
		if revealAuthorizationEnv {
			source.AuthorizationEnv = authorizationEnv
		}
	}
	return source, nil
}

func (e *Engine) getSource(ctx context.Context, id string, revealAuthorizationEnv bool) (ReplicationSource, error) {
	return scanSource(e.store.DB().QueryRowContext(ctx, e.store.Rebind(`SELECT `+sourceColumns+`
		FROM fidelity_replication_sources WHERE workspace=? AND id=?`), workspacectx.From(ctx), id), revealAuthorizationEnv)
}

func (e *Engine) GetSource(ctx context.Context, id string) (ReplicationSource, error) {
	return e.getSource(ctx, id, false)
}

func (e *Engine) ListSources(ctx context.Context) ([]ReplicationSource, error) {
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT `+sourceColumns+`
		FROM fidelity_replication_sources WHERE workspace=? ORDER BY name,id`), workspacectx.From(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []ReplicationSource{}
	for rows.Next() {
		source, err := scanSource(rows, false)
		if err != nil {
			return nil, err
		}
		items = append(items, source)
	}
	return items, rows.Err()
}

func (e *Engine) CreateSource(ctx context.Context, input ReplicationSourceInput) (ReplicationSource, error) {
	if err := validateSourceInput(&input, nil); err != nil {
		return ReplicationSource{}, err
	}
	now := time.Now().UTC()
	next := ""
	if input.Mode == "pull" && *input.Enabled {
		next = now.Add(time.Duration(input.IntervalSeconds) * time.Second).Format(time.RFC3339Nano)
	}
	source := ReplicationSource{
		ID: fidelityID("src_"), Workspace: workspacectx.From(ctx), Name: input.Name, Provider: input.Provider,
		Mode: input.Mode, URL: input.URL, AuthorizationEnv: input.AuthorizationEnv,
		IntervalSeconds: input.IntervalSeconds, Prune: input.Prune, ConflictPolicy: input.ConflictPolicy,
		Enabled: *input.Enabled, NextSyncAt: next, CreatedBy: actor(ctx),
		CreatedAt: now.Format(time.RFC3339Nano), UpdatedAt: now.Format(time.RFC3339Nano),
	}
	_, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`INSERT INTO fidelity_replication_sources
		(workspace,id,name,provider,mode,url,authorization_env,interval_seconds,prune,conflict_policy,enabled,
		attempts,next_sync_at,last_error,last_status,last_synced_at,lease_owner,lease_until,created_by,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`), source.Workspace, source.ID, source.Name, source.Provider,
		source.Mode, source.URL, source.AuthorizationEnv, source.IntervalSeconds, boolInt(source.Prune),
		source.ConflictPolicy, boolInt(source.Enabled), 0, source.NextSyncAt, "", "", "", "", "",
		source.CreatedBy, source.CreatedAt, source.UpdatedAt)
	if err != nil {
		return ReplicationSource{}, err
	}
	return e.GetSource(ctx, source.ID)
}

func (e *Engine) UpdateSource(ctx context.Context, id string, input ReplicationSourceInput) (ReplicationSource, error) {
	current, err := e.getSource(ctx, id, true)
	if err != nil {
		return ReplicationSource{}, err
	}
	if err := validateSourceInput(&input, &current); err != nil {
		return ReplicationSource{}, err
	}
	now := time.Now().UTC()
	next := ""
	if input.Mode == "pull" && *input.Enabled {
		next = now.Add(time.Duration(input.IntervalSeconds) * time.Second).Format(time.RFC3339Nano)
	}
	result, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`UPDATE fidelity_replication_sources SET
		name=?,provider=?,mode=?,url=?,authorization_env=?,interval_seconds=?,prune=?,conflict_policy=?,enabled=?,
		attempts=0,next_sync_at=?,last_error='',updated_at=? WHERE workspace=? AND id=?`), input.Name, input.Provider,
		input.Mode, input.URL, input.AuthorizationEnv, input.IntervalSeconds, boolInt(input.Prune), input.ConflictPolicy,
		boolInt(*input.Enabled), next, now.Format(time.RFC3339Nano), workspacectx.From(ctx), id)
	if err != nil {
		return ReplicationSource{}, err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return ReplicationSource{}, sql.ErrNoRows
	}
	return e.GetSource(ctx, id)
}

// DeleteSource detaches mirrored resources and deletes source metadata. It
// deliberately leaves the resources themselves intact so deleting a control
// object can never become an implicit bulk cloud-state deletion.
func (e *Engine) DeleteSource(ctx context.Context, id string) (bool, error) {
	workspace := workspacectx.From(ctx)
	tx, err := e.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, e.store.Rebind(`DELETE FROM fidelity_replica_resources WHERE workspace=? AND source_id=?`), workspace, id); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, e.store.Rebind(`DELETE FROM fidelity_replication_runs WHERE workspace=? AND source_id=?`), workspace, id); err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, e.store.Rebind(`DELETE FROM fidelity_replication_sources WHERE workspace=? AND id=?`), workspace, id)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	changed, _ := result.RowsAffected()
	return changed > 0, nil
}

func (e *Engine) acquireSource(ctx context.Context, id string) (ReplicationSource, error) {
	now := time.Now().UTC()
	leaseUntil := now.Add(e.leaseDuration).Format(time.RFC3339Nano)
	source, err := scanSource(e.store.DB().QueryRowContext(ctx, e.store.Rebind(`UPDATE fidelity_replication_sources
		SET lease_owner=?,lease_until=?,updated_at=? WHERE workspace=? AND id=? AND enabled=1
		AND (lease_until='' OR lease_until<?) RETURNING `+sourceColumns), e.nodeID, leaseUntil,
		now.Format(time.RFC3339Nano), workspacectx.From(ctx), id, now.Format(time.RFC3339Nano)), true)
	if err == sql.ErrNoRows {
		current, getErr := e.getSource(ctx, id, true)
		if getErr == sql.ErrNoRows {
			return ReplicationSource{}, sql.ErrNoRows
		}
		if getErr != nil {
			return ReplicationSource{}, getErr
		}
		if !current.Enabled {
			return ReplicationSource{}, fmt.Errorf("replication source is disabled")
		}
		return ReplicationSource{}, ErrSourceBusy
	}
	return source, err
}

func (e *Engine) renewSourceLease(ctx context.Context, source ReplicationSource) (bool, error) {
	now := time.Now().UTC()
	result, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`UPDATE fidelity_replication_sources SET
		lease_until=?,updated_at=? WHERE workspace=? AND id=? AND lease_owner=?`),
		now.Add(e.leaseDuration).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
		source.Workspace, source.ID, e.nodeID)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed == 1, err
}

// startSourceLeaseRenewal keeps a long-running sync exclusively owned by this
// replica. The returned stop function waits for the worker, so releaseSource
// cannot race a final renewal from the same operation.
func (e *Engine) startSourceLeaseRenewal(source ReplicationSource) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(e.leaseRenewal)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-e.done:
				return
			case <-ticker.C:
				renewed, err := e.renewSourceLease(ctx, source)
				if err != nil {
					e.logger.Warn("fidelity: renew replication lease", "workspace", source.Workspace, "source", source.ID, "err", err)
					continue
				}
				if !renewed {
					e.logger.Warn("fidelity: replication lease ownership lost", "workspace", source.Workspace, "source", source.ID)
					return
				}
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

func (e *Engine) releaseSource(ctx context.Context, source ReplicationSource, status, message string, success bool) error {
	now := time.Now().UTC()
	attempts := source.Attempts
	next, lastSynced := "", source.LastSyncedAt
	if success {
		attempts = 0
		message = ""
		lastSynced = now.Format(time.RFC3339Nano)
		if source.Mode == "pull" {
			next = now.Add(time.Duration(source.IntervalSeconds) * time.Second).Format(time.RFC3339Nano)
		}
	} else {
		attempts++
		if source.Mode == "pull" {
			delay := time.Minute
			for index := 1; index < attempts && delay < time.Hour; index++ {
				delay *= 2
			}
			if delay > time.Hour {
				delay = time.Hour
			}
			next = now.Add(delay).Format(time.RFC3339Nano)
		}
	}
	_, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`UPDATE fidelity_replication_sources SET
		attempts=?,next_sync_at=?,last_error=?,last_status=?,last_synced_at=?,lease_owner='',lease_until='',updated_at=?
		WHERE workspace=? AND id=? AND lease_owner=?`), attempts, next, trim(message, 2048), status, lastSynced,
		now.Format(time.RFC3339Nano), source.Workspace, source.ID, e.nodeID)
	return err
}
