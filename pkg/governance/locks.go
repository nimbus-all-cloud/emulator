package governance

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const LockOwnerHeader = "X-Nimbus-Lock-Owner"

// Lock is an advisory write guard. A path pattern applies to provider API
// paths; a resource ID applies when the caller supplies X-Nimbus-Resource-ID.
// Reads remain available while a lock is held.
type Lock struct {
	Workspace   string `json:"workspace"`
	ID          string `json:"id"`
	Provider    string `json:"provider,omitempty"`
	Service     string `json:"service,omitempty"`
	PathPattern string `json:"path_pattern,omitempty"`
	ResourceID  string `json:"resource_id,omitempty"`
	Owner       string `json:"owner"`
	Reason      string `json:"reason,omitempty"`
	ExpiresAt   string `json:"expires_at,omitempty"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

type lockInput struct {
	Provider    string `json:"provider"`
	Service     string `json:"service"`
	PathPattern string `json:"path_pattern"`
	ResourceID  string `json:"resource_id"`
	Owner       string `json:"owner"`
	Reason      string `json:"reason"`
	TTLSeconds  int64  `json:"ttl_seconds"`
}

func randomID(prefix string) string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return prefix + hex.EncodeToString(raw[:])
	}
	return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
}

func validateLockInput(input *lockInput) error {
	input.Provider = strings.ToLower(strings.TrimSpace(input.Provider))
	input.Service = strings.ToLower(strings.TrimSpace(input.Service))
	input.PathPattern = strings.TrimSpace(input.PathPattern)
	input.ResourceID = strings.TrimSpace(input.ResourceID)
	input.Owner = trimmed(input.Owner, 256)
	input.Reason = trimmed(input.Reason, 1024)
	if input.Provider != "" && input.Provider != "aws" && input.Provider != "azure" && input.Provider != "gcp" {
		return fmt.Errorf("provider must be aws, azure, gcp, or empty")
	}
	if input.PathPattern == "" && input.ResourceID == "" {
		return fmt.Errorf("path_pattern or resource_id is required")
	}
	if input.PathPattern != "" {
		if !strings.HasPrefix(input.PathPattern, "/") {
			return fmt.Errorf("path_pattern must begin with /")
		}
		if _, err := path.Match(input.PathPattern, input.PathPattern); err != nil {
			return fmt.Errorf("invalid path_pattern: %w", err)
		}
	}
	if input.Owner == "" {
		return fmt.Errorf("owner is required")
	}
	if input.TTLSeconds == 0 {
		input.TTLSeconds = 3600
	}
	if input.TTLSeconds < 1 || input.TTLSeconds > int64((7*24*time.Hour)/time.Second) {
		return fmt.Errorf("ttl_seconds must be between 1 and 604800")
	}
	return nil
}

func scanLock(scanner interface{ Scan(...any) error }) (Lock, error) {
	var lock Lock
	err := scanner.Scan(&lock.Workspace, &lock.ID, &lock.Provider, &lock.Service, &lock.PathPattern,
		&lock.ResourceID, &lock.Owner, &lock.Reason, &lock.ExpiresAt, &lock.CreatedAt, &lock.UpdatedAt)
	return lock, err
}

func (e *Engine) CreateLock(ctx context.Context, input lockInput) (Lock, error) {
	if err := validateLockInput(&input); err != nil {
		return Lock{}, err
	}
	now := time.Now().UTC()
	lock := Lock{
		Workspace: workspacectx.From(ctx), ID: randomID("lock_"), Provider: input.Provider,
		Service: input.Service, PathPattern: input.PathPattern, ResourceID: input.ResourceID,
		Owner: input.Owner, Reason: input.Reason, ExpiresAt: now.Add(time.Duration(input.TTLSeconds) * time.Second).Format(time.RFC3339Nano),
		CreatedAt: now.Format(time.RFC3339Nano), UpdatedAt: now.Format(time.RFC3339Nano),
	}
	_, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`INSERT INTO governance_locks
		(workspace,id,provider,service,path_pattern,resource_id,owner,reason,expires_at,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`), lock.Workspace, lock.ID, lock.Provider, lock.Service,
		lock.PathPattern, lock.ResourceID, lock.Owner, lock.Reason, lock.ExpiresAt, lock.CreatedAt, lock.UpdatedAt)
	return lock, err
}

func (e *Engine) ListLocks(ctx context.Context) ([]Lock, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT workspace,id,provider,service,path_pattern,
		resource_id,owner,reason,expires_at,created_at,updated_at FROM governance_locks
		WHERE workspace=? AND (expires_at='' OR expires_at>?) ORDER BY created_at,id`), workspacectx.From(ctx), now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	locks := []Lock{}
	for rows.Next() {
		lock, err := scanLock(rows)
		if err != nil {
			return nil, err
		}
		locks = append(locks, lock)
	}
	return locks, rows.Err()
}

func (e *Engine) DeleteLock(ctx context.Context, id, owner string, force bool) (bool, error) {
	workspace := workspacectx.From(ctx)
	query := `DELETE FROM governance_locks WHERE workspace=? AND id=?`
	args := []any{workspace, id}
	if !force {
		query += ` AND owner=?`
		args = append(args, strings.TrimSpace(owner))
	}
	result, err := e.store.DB().ExecContext(ctx, e.store.Rebind(query), args...)
	if err != nil {
		return false, err
	}
	changed, _ := result.RowsAffected()
	return changed > 0, nil
}

func callerLockOwner(request *http.Request) string {
	if owner := strings.TrimSpace(request.Header.Get(LockOwnerHeader)); owner != "" {
		return owner
	}
	if identity, ok := workspacectx.IdentityFrom(request.Context()); ok {
		return identity.Principal
	}
	return ""
}

func (e *Engine) blockingLock(request *http.Request, provider, service string) *Lock {
	locks, err := e.ListLocks(request.Context())
	if err != nil {
		e.logger.Warn("governance: inspect locks", "err", err)
		return nil
	}
	owner := callerLockOwner(request)
	resourceID := strings.TrimSpace(request.Header.Get("X-Nimbus-Resource-ID"))
	for _, lock := range locks {
		if lock.Owner == owner && owner != "" {
			continue
		}
		if lock.Provider != "" && lock.Provider != provider {
			continue
		}
		if lock.Service != "" && lock.Service != service {
			continue
		}
		matchesResource := lock.ResourceID != "" && resourceID != "" && lock.ResourceID == resourceID
		matchesPath := false
		if lock.PathPattern != "" {
			matchesPath, _ = path.Match(lock.PathPattern, request.URL.Path)
		}
		if matchesResource || matchesPath {
			copy := lock
			return &copy
		}
	}
	return nil
}
