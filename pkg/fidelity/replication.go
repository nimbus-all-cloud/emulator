package fidelity

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/sanitize"
	"github.com/nimbus-all-cloud/emulator/pkg/terraform"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const (
	maxInventoryBytes     = 10 << 20
	maxInventoryResources = 10000
	maxReplicationErrors  = 100
)

var normalizedResourcePart = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)

type replicaMapping struct {
	ExternalID  string
	ResourceID  string
	Fingerprint string
	LastSeenAt  string
}

func containsControl(value string) bool {
	return strings.IndexFunc(value, unicode.IsControl) >= 0
}

func normalizeInventoryField(index int, field, value string, maximum int) (string, error) {
	if containsControl(value) {
		return "", fmt.Errorf("resources[%d].%s must not contain control characters", index, field)
	}
	value = strings.TrimSpace(value)
	if len(value) > maximum {
		return "", fmt.Errorf("resources[%d].%s exceeds %d bytes", index, field, maximum)
	}
	return value, nil
}

func validateInventory(source ReplicationSource, inventory *Inventory) error {
	if inventory.Format != "nimbus-inventory-v1" {
		return fmt.Errorf("format must be nimbus-inventory-v1")
	}
	if inventory.GeneratedAt != "" {
		if _, err := time.Parse(time.RFC3339, inventory.GeneratedAt); err != nil {
			return fmt.Errorf("generated_at must be RFC3339")
		}
	}
	if len(inventory.Resources) > maxInventoryResources {
		return fmt.Errorf("inventory exceeds %d resources", maxInventoryResources)
	}
	seen := make(map[string]bool, len(inventory.Resources))
	for index := range inventory.Resources {
		resource := &inventory.Resources[index]
		var err error
		if resource.ExternalID, err = normalizeInventoryField(index, "external_id", resource.ExternalID, 1024); err != nil {
			return err
		}
		if resource.Provider, err = normalizeInventoryField(index, "provider", resource.Provider, 16); err != nil {
			return err
		}
		if resource.Service, err = normalizeInventoryField(index, "service", resource.Service, 128); err != nil {
			return err
		}
		if resource.Type, err = normalizeInventoryField(index, "type", resource.Type, 128); err != nil {
			return err
		}
		if resource.Name, err = normalizeInventoryField(index, "name", resource.Name, 1024); err != nil {
			return err
		}
		if resource.Region, err = normalizeInventoryField(index, "region", resource.Region, 128); err != nil {
			return err
		}
		resource.Provider = strings.ToLower(resource.Provider)
		resource.Service = strings.ToLower(resource.Service)
		resource.Type = strings.ToLower(resource.Type)
		resource.Region = strings.ToLower(resource.Region)
		if resource.ExternalID == "" {
			return fmt.Errorf("resources[%d].external_id is required", index)
		}
		if seen[resource.ExternalID] {
			return fmt.Errorf("duplicate external_id %q", resource.ExternalID)
		}
		seen[resource.ExternalID] = true
		if resource.Provider != "aws" && resource.Provider != "azure" && resource.Provider != "gcp" {
			return fmt.Errorf("resources[%d].provider must be aws, azure, or gcp", index)
		}
		if source.Provider != "" && source.Provider != resource.Provider {
			return fmt.Errorf("resources[%d].provider does not match source provider %s", index, source.Provider)
		}
		if !normalizedResourcePart.MatchString(resource.Service) || !normalizedResourcePart.MatchString(resource.Type) {
			return fmt.Errorf("resources[%d].service and type must be normalized identifiers", index)
		}
		if resource.Name == "" {
			return fmt.Errorf("resources[%d].name is required", index)
		}
		if resource.Attributes == nil {
			resource.Attributes = map[string]any{}
		}
		resource.Attributes = sanitize.Value(resource.Attributes).(map[string]any)
		raw, err := json.Marshal(resource.Attributes)
		if err != nil || len(raw) > 1<<20 {
			return fmt.Errorf("resources[%d].attributes must be valid JSON no larger than 1 MiB", index)
		}
	}
	return nil
}

func inventoryFingerprint(resource InventoryResource) string {
	raw, _ := json.Marshal(struct {
		Provider string         `json:"provider"`
		Service  string         `json:"service"`
		Type     string         `json:"type"`
		Name     string         `json:"name"`
		Region   string         `json:"region"`
		Attrs    map[string]any `json:"attributes"`
	}{resource.Provider, resource.Service, resource.Type, resource.Name, resource.Region, resource.Attributes})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func (e *Engine) createReplicationRun(ctx context.Context, source ReplicationSource, discovered int) (ReplicationRun, error) {
	run := ReplicationRun{
		Workspace: source.Workspace, SourceID: source.ID, Status: "running", Discovered: discovered,
		ErrorItems: []ReplicationItemError{}, StartedBy: actor(ctx), StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	raw, _ := json.Marshal(run.ErrorItems)
	err := e.store.DB().QueryRowContext(ctx, e.store.Rebind(`INSERT INTO fidelity_replication_runs
		(workspace,source_id,status,discovered,imported,updated,skipped,conflicted,registry_only,pruned,errors,
		error_items,started_by,started_at,completed_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`),
		run.Workspace, run.SourceID, run.Status, run.Discovered, 0, 0, 0, 0, 0, 0, 0, string(raw),
		run.StartedBy, run.StartedAt, "").Scan(&run.ID)
	return run, err
}

func (e *Engine) finishReplicationRun(ctx context.Context, run ReplicationRun) (ReplicationRun, error) {
	run.CompletedAt = time.Now().UTC().Format(time.RFC3339Nano)
	raw, _ := json.Marshal(run.ErrorItems)
	_, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`UPDATE fidelity_replication_runs SET
		status=?,discovered=?,imported=?,updated=?,skipped=?,conflicted=?,registry_only=?,pruned=?,errors=?,
		error_items=?,completed_at=? WHERE workspace=? AND id=?`), run.Status, run.Discovered, run.Imported,
		run.Updated, run.Skipped, run.Conflicted, run.RegistryOnly, run.Pruned, run.Errors, string(raw),
		run.CompletedAt, run.Workspace, run.ID)
	return run, err
}

func (run *ReplicationRun) addError(externalID, resourceID string, err error) {
	run.Errors++
	if len(run.ErrorItems) < maxReplicationErrors {
		run.ErrorItems = append(run.ErrorItems, ReplicationItemError{
			ExternalID: externalID, ResourceID: resourceID, Error: trim(err.Error(), 1024),
		})
	}
}

func (e *Engine) mapping(ctx context.Context, sourceID, externalID string) (*replicaMapping, error) {
	var mapping replicaMapping
	err := e.store.DB().QueryRowContext(ctx, e.store.Rebind(`SELECT external_id,resource_id,fingerprint,last_seen_at
		FROM fidelity_replica_resources WHERE workspace=? AND source_id=? AND external_id=?`),
		workspacectx.From(ctx), sourceID, externalID).Scan(&mapping.ExternalID, &mapping.ResourceID,
		&mapping.Fingerprint, &mapping.LastSeenAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &mapping, err
}

func (e *Engine) resourceOwner(ctx context.Context, resourceID string) (sourceID, externalID string, found bool, err error) {
	err = e.store.DB().QueryRowContext(ctx, e.store.Rebind(`SELECT source_id,external_id FROM fidelity_replica_resources
		WHERE workspace=? AND resource_id=?`), workspacectx.From(ctx), resourceID).Scan(&sourceID, &externalID)
	if err == sql.ErrNoRows {
		return "", "", false, nil
	}
	return sourceID, externalID, err == nil, err
}

func inventoryDBResource(resource InventoryResource) (db.Resource, string, error) {
	raw, err := json.Marshal(resource.Attributes)
	if err != nil {
		return db.Resource{}, "", err
	}
	item := db.Resource{
		Provider: resource.Provider, Service: resource.Service, Type: resource.Type,
		Name: resource.Name, Region: resource.Region, Attributes: string(raw),
	}
	item.ID = terraform.HydrationResourceID(item)
	return item, inventoryFingerprint(resource), nil
}

func (e *Engine) lockReplicationResource(ctx context.Context, resourceID string) (func(), error) {
	e.replicationMu.Lock()
	unlockLocal := func() { e.replicationMu.Unlock() }
	if e.store.Dialect() != db.DialectPostgres {
		return unlockLocal, nil
	}
	connection, err := e.store.DB().Conn(ctx)
	if err != nil {
		unlockLocal()
		return nil, err
	}
	key := "nimbus-replication-resource:" + workspacectx.From(ctx) + ":" + resourceID
	if _, err := connection.ExecContext(ctx, e.store.Rebind(`SELECT pg_advisory_lock(hashtext(?))`), key); err != nil {
		connection.Close()
		unlockLocal()
		return nil, err
	}
	return func() {
		_, _ = connection.ExecContext(context.Background(), e.store.Rebind(`SELECT pg_advisory_unlock(hashtext(?))`), key)
		_ = connection.Close()
		unlockLocal()
	}, nil
}

func (e *Engine) applyInventoryResource(ctx context.Context, source ReplicationSource, resource InventoryResource, run *ReplicationRun) {
	item, fingerprint, err := inventoryDBResource(resource)
	if err != nil {
		run.addError(resource.ExternalID, "", err)
		return
	}
	unlock, err := e.lockReplicationResource(ctx, item.ID)
	if err != nil {
		run.addError(resource.ExternalID, item.ID, err)
		return
	}
	defer unlock()

	current, err := e.mapping(ctx, source.ID, resource.ExternalID)
	if err != nil {
		run.addError(resource.ExternalID, item.ID, err)
		return
	}
	ownerSource, ownerExternal, owned, err := e.resourceOwner(ctx, item.ID)
	if err != nil {
		run.addError(resource.ExternalID, item.ID, err)
		return
	}
	existing, err := e.store.GetResourceContext(ctx, item.ID)
	if err != nil {
		run.addError(resource.ExternalID, item.ID, err)
		return
	}
	sameMapping := current != nil && current.ResourceID == item.ID
	conflict := owned && (ownerSource != source.ID || ownerExternal != resource.ExternalID) || existing != nil && !sameMapping
	if conflict && source.ConflictPolicy == "skip" {
		run.Conflicted++
		return
	}
	if sameMapping && current.Fingerprint == fingerprint && existing != nil {
		_, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`UPDATE fidelity_replica_resources SET last_seen_at=?
			WHERE workspace=? AND source_id=? AND external_id=?`), time.Now().UTC().Format(time.RFC3339Nano),
			source.Workspace, source.ID, resource.ExternalID)
		if err != nil {
			run.addError(resource.ExternalID, item.ID, err)
		} else {
			run.Skipped++
		}
		return
	}

	prior := existing
	resourceID, registryOnly, err := terraform.HydrateResourceContext(ctx, e.store, item)
	if err != nil {
		run.addError(resource.ExternalID, item.ID, err)
		return
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := e.store.DB().BeginTx(ctx, nil)
	if err == nil {
		if conflict && source.ConflictPolicy == "overwrite" {
			_, err = tx.ExecContext(ctx, e.store.Rebind(`DELETE FROM fidelity_replica_resources
				WHERE workspace=? AND resource_id=? AND NOT (source_id=? AND external_id=?)`),
				source.Workspace, resourceID, source.ID, resource.ExternalID)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, e.store.Rebind(`INSERT INTO fidelity_replica_resources
				(workspace,source_id,external_id,resource_id,fingerprint,last_seen_at) VALUES (?,?,?,?,?,?)
				ON CONFLICT(workspace,source_id,external_id) DO UPDATE SET resource_id=excluded.resource_id,
				fingerprint=excluded.fingerprint,last_seen_at=excluded.last_seen_at`), source.Workspace, source.ID,
				resource.ExternalID, resourceID, fingerprint, now)
		}
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	if err != nil {
		if prior == nil {
			_ = terraform.RemoveHydratedResourceContext(ctx, e.store, resourceID)
		} else {
			_, _, _ = terraform.HydrateResourceContext(ctx, e.store, *prior)
		}
		run.addError(resource.ExternalID, resourceID, fmt.Errorf("record source ownership: %w", err))
		return
	}
	if current != nil && current.ResourceID != resourceID {
		if err := terraform.RemoveHydratedResourceContext(ctx, e.store, current.ResourceID); err != nil {
			run.addError(resource.ExternalID, current.ResourceID, fmt.Errorf("remove renamed mirror: %w", err))
		}
	}
	if registryOnly {
		run.RegistryOnly++
	}
	if current == nil && prior == nil {
		run.Imported++
	} else {
		run.Updated++
	}
}

func (e *Engine) pruneInventory(ctx context.Context, source ReplicationSource, seen map[string]bool, run *ReplicationRun) {
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT external_id,resource_id,fingerprint,last_seen_at
		FROM fidelity_replica_resources WHERE workspace=? AND source_id=? ORDER BY external_id`), source.Workspace, source.ID)
	if err != nil {
		run.addError("", "", err)
		return
	}
	mappings := []replicaMapping{}
	for rows.Next() {
		var mapping replicaMapping
		if err := rows.Scan(&mapping.ExternalID, &mapping.ResourceID, &mapping.Fingerprint, &mapping.LastSeenAt); err != nil {
			rows.Close()
			run.addError("", "", err)
			return
		}
		mappings = append(mappings, mapping)
	}
	if err := rows.Close(); err != nil {
		run.addError("", "", err)
		return
	}
	for _, mapping := range mappings {
		if seen[mapping.ExternalID] {
			continue
		}
		unlock, err := e.lockReplicationResource(ctx, mapping.ResourceID)
		if err != nil {
			run.addError(mapping.ExternalID, mapping.ResourceID, err)
			continue
		}
		current, lookupErr := e.mapping(ctx, source.ID, mapping.ExternalID)
		if lookupErr == nil && current != nil && current.ResourceID == mapping.ResourceID {
			if removeErr := terraform.RemoveHydratedResourceContext(ctx, e.store, mapping.ResourceID); removeErr != nil {
				err = removeErr
			} else {
				_, err = e.store.DB().ExecContext(ctx, e.store.Rebind(`DELETE FROM fidelity_replica_resources
					WHERE workspace=? AND source_id=? AND external_id=? AND resource_id=?`), source.Workspace,
					source.ID, mapping.ExternalID, mapping.ResourceID)
			}
		} else {
			err = lookupErr
		}
		unlock()
		if err != nil {
			run.addError(mapping.ExternalID, mapping.ResourceID, err)
		} else {
			run.Pruned++
		}
	}
}

func (e *Engine) syncInventory(ctx context.Context, source ReplicationSource, inventory Inventory) (ReplicationRun, error) {
	run, err := e.createReplicationRun(ctx, source, len(inventory.Resources))
	if err != nil {
		return ReplicationRun{}, err
	}
	if err := validateInventory(source, &inventory); err != nil {
		run.Status = "failed"
		run.addError("", "", err)
		finished, finishErr := e.finishReplicationRun(ctx, run)
		return finished, errors.Join(err, finishErr)
	}
	seen := make(map[string]bool, len(inventory.Resources))
	for _, resource := range inventory.Resources {
		seen[resource.ExternalID] = true
		e.applyInventoryResource(ctx, source, resource, &run)
	}
	if source.Prune && run.Errors == 0 {
		e.pruneInventory(ctx, source, seen, &run)
	}
	run.Status = "completed"
	var syncErr error
	if run.Errors > 0 {
		run.Status = "partial"
		syncErr = fmt.Errorf("replication completed with %d item errors", run.Errors)
	}
	finished, finishErr := e.finishReplicationRun(ctx, run)
	return finished, errors.Join(syncErr, finishErr)
}

func (e *Engine) PushInventory(ctx context.Context, sourceID string, inventory Inventory) (ReplicationRun, error) {
	source, err := e.acquireSource(ctx, sourceID)
	if err != nil {
		return ReplicationRun{}, err
	}
	if source.Mode != "push" {
		_ = e.releaseSource(ctx, source, "failed", "source mode is not push", false)
		return ReplicationRun{}, fmt.Errorf("source mode is not push")
	}
	stopRenewal := e.startSourceLeaseRenewal(source)
	run, syncErr := e.syncInventory(ctx, source, inventory)
	stopRenewal()
	releaseErr := e.releaseSource(ctx, source, run.Status, errorString(syncErr), syncErr == nil)
	return run, errors.Join(syncErr, releaseErr)
}

func errorString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func scanReplicationRun(scanner interface{ Scan(...any) error }) (ReplicationRun, error) {
	var run ReplicationRun
	var raw string
	err := scanner.Scan(&run.ID, &run.Workspace, &run.SourceID, &run.Status, &run.Discovered, &run.Imported,
		&run.Updated, &run.Skipped, &run.Conflicted, &run.RegistryOnly, &run.Pruned, &run.Errors,
		&raw, &run.StartedBy, &run.StartedAt, &run.CompletedAt)
	if err == nil {
		_ = json.Unmarshal([]byte(raw), &run.ErrorItems)
		if run.ErrorItems == nil {
			run.ErrorItems = []ReplicationItemError{}
		}
	}
	return run, err
}

func (e *Engine) ListReplicationRuns(ctx context.Context, sourceID string, limit int) ([]ReplicationRun, error) {
	if limit < 1 || limit > 500 {
		limit = 100
	}
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT id,workspace,source_id,status,discovered,
		imported,updated,skipped,conflicted,registry_only,pruned,errors,error_items,started_by,started_at,completed_at
		FROM fidelity_replication_runs WHERE workspace=? AND source_id=? ORDER BY id DESC LIMIT ?`),
		workspacectx.From(ctx), sourceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := []ReplicationRun{}
	for rows.Next() {
		run, err := scanReplicationRun(rows)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

func sortedInventoryIDs(inventory Inventory) []string {
	ids := make([]string, 0, len(inventory.Resources))
	for _, resource := range inventory.Resources {
		ids = append(ids, resource.ExternalID)
	}
	sort.Strings(ids)
	return ids
}
