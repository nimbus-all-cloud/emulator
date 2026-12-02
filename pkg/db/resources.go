package db

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/nimbus-all-cloud/emulator/pkg/admissionctx"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// Resource is the uniform view of any emulated cloud resource (SPEC §4.3).
// ID is the canonical "provider/service/type/name" key.
type Resource struct {
	Workspace   string  `json:"workspace"`
	ID          string  `json:"id"`
	Provider    string  `json:"provider"`
	Service     string  `json:"service"`
	Type        string  `json:"type"`
	Name        string  `json:"name"`
	Region      string  `json:"region"`
	Attributes  string  `json:"attributes"` // JSON blob of full resource state
	CostMonthly float64 `json:"cost_monthly"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
}

// ResourceAdmissionState is the pre-mutation workspace/resource snapshot
// computed inside the serialized registry transaction.
type ResourceAdmissionState struct {
	Exists               bool
	CurrentCount         int
	CurrentMonthlyCost   float64
	CurrentStorageBytes  int64
	ExistingMonthlyCost  float64
	ExistingStorageBytes int64
}

// ResourceAdmissionFunc is an optional, process-local control-plane hook run
// inside the same serialized transaction as a registry upsert. The snapshot
// makes resource, projected-cost, and registry-storage quotas atomic for
// SQLite and for concurrent PostgreSQL replicas.
type ResourceAdmissionFunc func(ctx context.Context, resource *Resource, state ResourceAdmissionState) error

// ResourceEvent reports a committed registry lifecycle change. Observers must
// be fast and must not mutate the same resource recursively.
type ResourceEvent struct {
	Action   string   `json:"action"` // create | update | delete
	Resource Resource `json:"resource"`
}

type ResourceObserverFunc func(context.Context, ResourceEvent)

// SetResourceHooks installs optional governance hooks. Passing nil values
// removes them. The hooks are deliberately generic so the db package remains
// independent from licensing/governance policy.
func (s *Store) SetResourceHooks(admission ResourceAdmissionFunc, observer ResourceObserverFunc) {
	s.resourceMu.Lock()
	s.resourceAdmission = admission
	s.resourceObserver = observer
	s.resourceMu.Unlock()
}

func (s *Store) resourceHooks() (ResourceAdmissionFunc, ResourceObserverFunc) {
	s.resourceMu.RLock()
	defer s.resourceMu.RUnlock()
	return s.resourceAdmission, s.resourceObserver
}

// ResourceID builds the canonical registry key.
func ResourceID(provider, service, typ, name string) string {
	return provider + "/" + service + "/" + typ + "/" + name
}

// RegisterResource upserts r into the resources registry. r.ID is derived
// when empty; created_at is preserved across upserts.
func (s *Store) RegisterResource(r Resource) error {
	return s.RegisterResourceContext(context.Background(), r)
}

// RegisterResourceContext upserts a resource inside the request workspace.
func (s *Store) RegisterResourceContext(ctx context.Context, r Resource) error {
	if prior := admissionctx.Err(ctx); prior != nil {
		return prior
	}
	if r.Provider == "" || r.Service == "" || r.Type == "" || r.Name == "" {
		return fmt.Errorf("db: resource requires provider, service, type and name")
	}
	if r.ID == "" {
		r.ID = ResourceID(r.Provider, r.Service, r.Type, r.Name)
	}
	if r.Attributes == "" {
		r.Attributes = "{}"
	}
	ts := s.timestamp(ctx)
	if r.CreatedAt == "" {
		r.CreatedAt = ts
	}
	r.UpdatedAt = ts
	r.Workspace = workspacectx.From(ctx)
	admission, observer := s.resourceHooks()
	if admission != nil || observer != nil {
		return s.registerResourceWithHooks(ctx, r, admission, observer)
	}
	// ON CONFLICT upsert syntax is shared by SQLite and Postgres.
	q := s.Rebind(`INSERT INTO resources
		(workspace, id, provider, service, type, name, region, attributes, cost_monthly, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(workspace, id) DO UPDATE SET
			provider=excluded.provider, service=excluded.service, type=excluded.type,
			name=excluded.name, region=excluded.region, attributes=excluded.attributes,
			cost_monthly=excluded.cost_monthly, updated_at=excluded.updated_at`)
	_, err := s.db.Exec(q, r.Workspace, r.ID, r.Provider, r.Service, r.Type, r.Name, r.Region,
		r.Attributes, r.CostMonthly, r.CreatedAt, r.UpdatedAt)
	if err != nil {
		return fmt.Errorf("db: register resource %s: %w", r.ID, err)
	}
	return nil
}

func resourceUpsertSQL() string {
	return `INSERT INTO resources
		(workspace, id, provider, service, type, name, region, attributes, cost_monthly, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(workspace, id) DO UPDATE SET
			provider=excluded.provider, service=excluded.service, type=excluded.type,
			name=excluded.name, region=excluded.region, attributes=excluded.attributes,
			cost_monthly=excluded.cost_monthly, updated_at=excluded.updated_at`
}

func (s *Store) registerResourceWithHooks(ctx context.Context, r Resource, admission ResourceAdmissionFunc, observer ResourceObserverFunc) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db: begin governed resource registration: %w", err)
	}
	defer tx.Rollback()
	if s.dialect == DialectPostgres {
		if _, err := tx.ExecContext(ctx, s.Rebind(`SELECT pg_advisory_xact_lock(hashtext(?))`), "nimbus-resource-admission:"+r.Workspace); err != nil {
			return fmt.Errorf("db: lock governed resource registration: %w", err)
		}
	}
	state := ResourceAdmissionState{}
	if err := tx.QueryRowContext(ctx, s.Rebind(`SELECT COUNT(*),COALESCE(MAX(cost_monthly),0),
		COALESCE(MAX(LENGTH(id)+LENGTH(name)+LENGTH(attributes)),0)
		FROM resources WHERE workspace=? AND id=?`), r.Workspace, r.ID).
		Scan(&state.CurrentCount, &state.ExistingMonthlyCost, &state.ExistingStorageBytes); err != nil {
		return fmt.Errorf("db: inspect governed resource %s: %w", r.ID, err)
	}
	state.Exists = state.CurrentCount > 0
	if err := tx.QueryRowContext(ctx, s.Rebind(`SELECT COUNT(*),COALESCE(SUM(cost_monthly),0),
		COALESCE(SUM(LENGTH(id)+LENGTH(name)+LENGTH(attributes)),0)
		FROM resources WHERE workspace=?`), r.Workspace).
		Scan(&state.CurrentCount, &state.CurrentMonthlyCost, &state.CurrentStorageBytes); err != nil {
		return fmt.Errorf("db: inspect governed workspace totals: %w", err)
	}
	if admission != nil {
		if err := admission(ctx, &r, state); err != nil {
			admissionctx.Record(ctx, err)
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, s.Rebind(resourceUpsertSQL()), r.Workspace, r.ID, r.Provider, r.Service, r.Type, r.Name, r.Region,
		r.Attributes, r.CostMonthly, r.CreatedAt, r.UpdatedAt); err != nil {
		return fmt.Errorf("db: register resource %s: %w", r.ID, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db: commit governed resource %s: %w", r.ID, err)
	}
	if observer != nil {
		action := "create"
		if state.Exists {
			action = "update"
		}
		observer(ctx, ResourceEvent{Action: action, Resource: r})
	}
	return nil
}

// DeregisterResource removes the resource identified by its parts.
func (s *Store) DeregisterResource(provider, service, typ, name string) error {
	return s.DeregisterResourceContext(context.Background(), provider, service, typ, name)
}

func (s *Store) DeregisterResourceContext(ctx context.Context, provider, service, typ, name string) error {
	return s.DeregisterResourceIDContext(ctx, ResourceID(provider, service, typ, name))
}

// DeregisterResourceIDContext removes an exact canonical registry ID. Unlike
// DeregisterResourceContext it also supports region-qualified IDs used by
// replicated and expanded AWS resources.
func (s *Store) DeregisterResourceIDContext(ctx context.Context, id string) error {
	if id == "" {
		return fmt.Errorf("db: resource id is required")
	}
	_, observer := s.resourceHooks()
	if observer != nil {
		return s.deregisterResourceIDWithObserver(ctx, id, observer)
	}
	_, err := s.db.ExecContext(ctx, s.Rebind(`DELETE FROM resources WHERE workspace = ? AND id = ?`),
		workspacectx.From(ctx), id)
	if err != nil {
		return fmt.Errorf("db: deregister resource: %w", err)
	}
	return nil
}

func (s *Store) deregisterResourceWithObserver(ctx context.Context, provider, service, typ, name string, observer ResourceObserverFunc) error {
	return s.deregisterResourceIDWithObserver(ctx, ResourceID(provider, service, typ, name), observer)
}

func (s *Store) deregisterResourceIDWithObserver(ctx context.Context, id string, observer ResourceObserverFunc) error {
	workspace := workspacectx.From(ctx)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("db: begin governed deregistration: %w", err)
	}
	defer tx.Rollback()
	resource, err := scanResource(tx.QueryRowContext(ctx, s.Rebind(`SELECT workspace,id,provider,service,type,name,region,
		attributes,cost_monthly,created_at,updated_at FROM resources WHERE workspace=? AND id=?`), workspace, id))
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("db: inspect resource before deregistration: %w", err)
	}
	if _, err := tx.ExecContext(ctx, s.Rebind(`DELETE FROM resources WHERE workspace=? AND id=?`), workspace, id); err != nil {
		return fmt.Errorf("db: deregister resource: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("db: commit governed deregistration: %w", err)
	}
	if resource != nil {
		observer(ctx, ResourceEvent{Action: "delete", Resource: *resource})
	}
	return nil
}

// GetResource returns one resource by canonical ID, or nil when absent.
func (s *Store) GetResource(id string) (*Resource, error) {
	return s.GetResourceContext(context.Background(), id)
}

func (s *Store) GetResourceContext(ctx context.Context, id string) (*Resource, error) {
	row := s.db.QueryRow(s.Rebind(`SELECT workspace, id, provider, service, type, name, region,
		attributes, cost_monthly, created_at, updated_at FROM resources WHERE workspace = ? AND id = ?`), workspacectx.From(ctx), id)
	r, err := scanResource(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("db: get resource %s: %w", id, err)
	}
	return r, nil
}

// ListResources lists resources, optionally filtered by provider and/or
// service (empty string = no filter), ordered by id.
func (s *Store) ListResources(provider, service string) ([]Resource, error) {
	return s.ListResourcesContext(context.Background(), provider, service)
}

func (s *Store) ListResourcesContext(ctx context.Context, provider, service string) ([]Resource, error) {
	q := `SELECT workspace, id, provider, service, type, name, region, attributes, cost_monthly,
		created_at, updated_at FROM resources`
	args := []any{workspacectx.From(ctx)}
	where := ` AND workspace = ?`
	if provider != "" {
		where += ` AND provider = ?`
		args = append(args, provider)
	}
	if service != "" {
		where += ` AND service = ?`
		args = append(args, service)
	}
	q += ` WHERE ` + where[len(" AND "):]
	q += ` ORDER BY id`
	rows, err := s.db.Query(s.Rebind(q), args...)
	if err != nil {
		return nil, fmt.Errorf("db: list resources: %w", err)
	}
	defer rows.Close()
	var out []Resource
	for rows.Next() {
		r, err := scanResource(rows)
		if err != nil {
			return nil, fmt.Errorf("db: list resources: %w", err)
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// CountResourcesByProvider returns resource counts keyed by provider.
func (s *Store) CountResourcesByProvider() (map[string]int, error) {
	return s.CountResourcesByProviderContext(context.Background())
}

func (s *Store) CountResourcesByProviderContext(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.Query(s.Rebind(`SELECT provider, COUNT(*) FROM resources WHERE workspace = ? GROUP BY provider`), workspacectx.From(ctx))
	if err != nil {
		return nil, fmt.Errorf("db: count resources: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var p string
		var n int
		if err := rows.Scan(&p, &n); err != nil {
			return nil, fmt.Errorf("db: count resources: %w", err)
		}
		out[p] = n
	}
	return out, rows.Err()
}

// UpdateResourceCost stores the last computed monthly estimate (SPEC §8.5).
func (s *Store) UpdateResourceCost(id string, cost float64) error {
	return s.UpdateResourceCostContext(context.Background(), id, cost)
}

func (s *Store) UpdateResourceCostContext(ctx context.Context, id string, cost float64) error {
	_, err := s.db.Exec(s.Rebind(`UPDATE resources SET cost_monthly = ?, updated_at = ? WHERE workspace = ? AND id = ?`),
		cost, s.timestamp(ctx), workspacectx.From(ctx), id)
	if err != nil {
		return fmt.Errorf("db: update resource cost %s: %w", id, err)
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanResource(row rowScanner) (*Resource, error) {
	var r Resource
	err := row.Scan(&r.Workspace, &r.ID, &r.Provider, &r.Service, &r.Type, &r.Name, &r.Region,
		&r.Attributes, &r.CostMonthly, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// Link records a relationship between two resources (SPEC §8.1).
type Link struct {
	ID        int64  `json:"id"`
	Workspace string `json:"workspace"`
	FromID    string `json:"from_id"`
	ToID      string `json:"to_id"`
	LinkType  string `json:"link_type"` // triggers | subscribes | reads | references
	CreatedAt string `json:"created_at"`
}

// AddLink records a relationship edge between two resources.
func (s *Store) AddLink(fromID, toID, linkType string) error {
	return s.AddLinkContext(context.Background(), fromID, toID, linkType)
}

func (s *Store) AddLinkContext(ctx context.Context, fromID, toID, linkType string) error {
	_, err := s.db.Exec(s.Rebind(
		`INSERT INTO resource_links(workspace, from_id, to_id, link_type, created_at) VALUES (?, ?, ?, ?, ?)`),
		workspacectx.From(ctx), fromID, toID, linkType, s.timestamp(ctx))
	if err != nil {
		return fmt.Errorf("db: add link %s -> %s: %w", fromID, toID, err)
	}
	return nil
}

// RemoveLinksFor deletes every edge touching the given resource id.
func (s *Store) RemoveLinksFor(resourceID string) error {
	return s.RemoveLinksForContext(context.Background(), resourceID)
}

func (s *Store) RemoveLinksForContext(ctx context.Context, resourceID string) error {
	_, err := s.db.Exec(s.Rebind(`DELETE FROM resource_links WHERE workspace = ? AND (from_id = ? OR to_id = ?)`),
		workspacectx.From(ctx), resourceID, resourceID)
	if err != nil {
		return fmt.Errorf("db: remove links for %s: %w", resourceID, err)
	}
	return nil
}

// ListLinks returns all topology edges, ordered by id.
func (s *Store) ListLinks() ([]Link, error) {
	return s.ListLinksContext(context.Background())
}

func (s *Store) ListLinksContext(ctx context.Context) ([]Link, error) {
	rows, err := s.db.Query(s.Rebind(`SELECT id, workspace, from_id, to_id, link_type, created_at FROM resource_links WHERE workspace = ? ORDER BY id`), workspacectx.From(ctx))
	if err != nil {
		return nil, fmt.Errorf("db: list links: %w", err)
	}
	defer rows.Close()
	var out []Link
	for rows.Next() {
		var l Link
		if err := rows.Scan(&l.ID, &l.Workspace, &l.FromID, &l.ToID, &l.LinkType, &l.CreatedAt); err != nil {
			return nil, fmt.Errorf("db: list links: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
