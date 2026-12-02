// Package chaos implements Phase-2 chaos/fault injection and the
// deterministic clock (SPEC-PHASE2 §3).
//
// Fault injection: an Engine matches provider calls against chaos_rules
// (namespace/provider/service/path_pattern) and injects latency and/or
// probabilistic short-circuit errors. Rules are cached for 1s so the
// interceptor costs ~nothing when no rules exist.
//
// Deterministic clock: the Engine owns workspace-local clock state (persisted
// in chaos_clock) and attaches it to db.Store — frozen (constant time), scaled
// (rate from an anchor), or real time. Resource timestamps in other workspaces
// and operational/security clocks remain real. Latency sleeps are always real
// wall-clock sleeps, even under a frozen clock.
//
// Everything is OFF by default: no rules → passthrough; no clock row →
// real time.
package chaos

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/cluster"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// Rule is one chaos rule (row in chaos_rules). Empty matcher fields are
// wildcards: a rule with all matchers empty is global and applies to every
// provider call. An empty Namespace is the global namespace and applies to
// requests with any (or no) X-Nimbus-Namespace header; a non-empty namespace
// applies only to requests carrying that exact header.
type Rule struct {
	ID          int64   `json:"id"`
	Workspace   string  `json:"workspace,omitempty"`
	Namespace   string  `json:"namespace,omitempty"`
	Provider    string  `json:"provider,omitempty"`
	Service     string  `json:"service,omitempty"`
	PathPattern string  `json:"path_pattern,omitempty"`
	LatencyMS   int     `json:"latency_ms"`
	ErrorRate   float64 `json:"error_rate"`
	ErrorStatus int     `json:"error_status,omitempty"`
	ErrorBody   string  `json:"error_body,omitempty"`
	Enabled     bool    `json:"enabled"`
	CreatedAt   string  `json:"created_at"`
}

// Migrations returns the chaos schema (prefix "chaos/", SPEC-PHASE2 §3).
// The DDL is dialect-aware via st.AutoID().
func Migrations(st *db.Store) []db.Migration {
	return []db.Migration{{
		Name: "chaos/001_init",
		SQL: `
CREATE TABLE IF NOT EXISTS chaos_rules (
	id ` + st.AutoID() + `,
	namespace TEXT NOT NULL DEFAULT '',
	provider TEXT NOT NULL DEFAULT '',
	service TEXT NOT NULL DEFAULT '',
	path_pattern TEXT NOT NULL DEFAULT '',
	latency_ms INTEGER NOT NULL DEFAULT 0,
	error_rate REAL NOT NULL DEFAULT 0,
	error_status INTEGER NOT NULL DEFAULT 0,
	error_body TEXT NOT NULL DEFAULT '',
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at TEXT
);
CREATE TABLE IF NOT EXISTS chaos_clock (
	id INTEGER PRIMARY KEY,
	frozen INTEGER NOT NULL DEFAULT 0,
	frozen_time TEXT NOT NULL DEFAULT '',
		rate REAL NOT NULL DEFAULT 1
);`}, {
		Name:        "chaos/002_workspace_scope",
		Maintenance: true,
		Apply:       applyWorkspaceMigration,
	}, {
		Name: "chaos/003_stateful_scenarios",
		SQL: `
CREATE TABLE IF NOT EXISTS chaos_scenarios (
	id ` + st.AutoID() + `,
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	namespace TEXT NOT NULL DEFAULT '',
	provider TEXT NOT NULL DEFAULT '',
	service TEXT NOT NULL DEFAULT '',
	path_pattern TEXT NOT NULL DEFAULT '',
	enabled INTEGER NOT NULL DEFAULT 1,
	repeat_scenario INTEGER NOT NULL DEFAULT 0,
	steps_json TEXT NOT NULL,
	cursor_step INTEGER NOT NULL DEFAULT 0,
	cursor_call INTEGER NOT NULL DEFAULT 0,
	total_calls BIGINT NOT NULL DEFAULT 0,
	completed INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_chaos_scenarios_workspace_name
	ON chaos_scenarios(workspace,name);
CREATE INDEX IF NOT EXISTS idx_chaos_scenarios_match
	ON chaos_scenarios(workspace,enabled,provider,service);`},
	}
}

func applyWorkspaceMigration(st *db.Store, tx *sql.Tx) error {
	if st.Dialect() == db.DialectPostgres {
		statements := []string{
			`SELECT pg_advisory_xact_lock(564922043)`,
			`ALTER TABLE chaos_rules ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default'`,
			`CREATE INDEX idx_chaos_rules_workspace ON chaos_rules(workspace,id)`,
			`ALTER TABLE chaos_clock ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default'`,
			`ALTER TABLE chaos_clock DROP CONSTRAINT chaos_clock_pkey`,
			`ALTER TABLE chaos_clock ADD PRIMARY KEY(workspace,id)`,
		}
		for _, statement := range statements {
			if _, err := tx.Exec(statement); err != nil {
				return err
			}
		}
		return nil
	}
	statements := []string{
		`ALTER TABLE chaos_rules ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default'`,
		`CREATE INDEX idx_chaos_rules_workspace ON chaos_rules(workspace,id)`,
		`ALTER TABLE chaos_clock RENAME TO chaos_clock_pre_workspace`,
		`CREATE TABLE chaos_clock (workspace TEXT NOT NULL DEFAULT 'default',id INTEGER NOT NULL,frozen INTEGER NOT NULL DEFAULT 0,frozen_time TEXT NOT NULL DEFAULT '',rate REAL NOT NULL DEFAULT 1,PRIMARY KEY(workspace,id))`,
		`INSERT INTO chaos_clock(workspace,id,frozen,frozen_time,rate) SELECT 'default',id,frozen,frozen_time,rate FROM chaos_clock_pre_workspace`,
		`DROP TABLE chaos_clock_pre_workspace`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil {
			return err
		}
	}
	return nil
}

// Engine injects faults into provider calls and owns the deterministic
// clock. Construct with New after applying Migrations.
type Engine struct {
	store *db.Store
	bus   *cluster.Bus

	mu              sync.Mutex
	rules           []Rule    // cached enabled rules
	rulesLoaded     time.Time // cache timestamp (1s TTL)
	scenarios       []Scenario
	scenariosLoaded time.Time
	scenarioMu      sync.Mutex

	clocks map[string]clockState
	done   chan struct{}
	cancel func()
	once   sync.Once
}

// Option configures optional cross-replica integrations.
type Option func(*Engine)

func WithBus(bus *cluster.Bus) Option { return func(engine *Engine) { engine.bus = bus } }

// New builds the Engine and restores every persisted workspace clock onto the
// store. A fresh database leaves real time untouched.
func New(store *db.Store, options ...Option) (*Engine, error) {
	e := &Engine{store: store, clocks: map[string]clockState{}, done: make(chan struct{})}
	for _, option := range options {
		option(e)
	}
	clocks, err := e.loadClocks()
	if err != nil {
		return nil, err
	}
	for workspace, state := range clocks {
		e.clocks[workspace] = state
		e.applyClock(workspace, state)
	}
	if e.bus != nil {
		events, cancel := e.bus.Subscribe("")
		e.cancel = cancel
		go e.watchCluster(events)
	}
	return e, nil
}

func (e *Engine) watchCluster(events <-chan cluster.Event) {
	for {
		select {
		case <-e.done:
			return
		case event := <-events:
			switch event.Topic {
			case cluster.TopicChaosRules:
				e.invalidateCache()
			case cluster.TopicChaosClock:
				_ = e.refreshClock(event.Workspace)
			case cluster.TopicChaosScenarios:
				e.invalidateScenarioCache()
			}
		}
	}
}

func (e *Engine) Close() {
	e.once.Do(func() {
		close(e.done)
		if e.cancel != nil {
			e.cancel()
		}
	})
}

func (e *Engine) notify(ctx context.Context, topic string, payload any) {
	if e.bus != nil {
		_ = e.bus.Publish(ctx, topic, payload)
	}
}

// --- rule store -----------------------------------------------------------

// ListRules returns all rules (enabled and disabled), ordered by id.
func (e *Engine) ListRules() ([]Rule, error) {
	return e.ListRulesContext(context.Background())
}

func (e *Engine) ListRulesContext(ctx context.Context) ([]Rule, error) {
	rows, err := e.store.DB().Query(e.store.Rebind(`SELECT id, workspace, namespace, provider, service,
		path_pattern, latency_ms, error_rate, error_status, error_body, enabled,
		COALESCE(created_at, '') FROM chaos_rules WHERE workspace = ? ORDER BY id`),
		workspacectx.From(ctx))
	if err != nil {
		return nil, fmt.Errorf("chaos: list rules: %w", err)
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type ruleScanner interface {
	Scan(dest ...any) error
}

func scanRule(rows ruleScanner) (Rule, error) {
	var r Rule
	var enabled int
	err := rows.Scan(&r.ID, &r.Workspace, &r.Namespace, &r.Provider, &r.Service,
		&r.PathPattern, &r.LatencyMS, &r.ErrorRate, &r.ErrorStatus,
		&r.ErrorBody, &enabled, &r.CreatedAt)
	r.Enabled = enabled != 0
	if err != nil {
		return Rule{}, fmt.Errorf("chaos: scan rule: %w", err)
	}
	return r, nil
}

// CreateRule inserts r and returns it with ID/CreatedAt populated.
func (e *Engine) CreateRule(r Rule) (Rule, error) {
	return e.CreateRuleContext(context.Background(), r)
}

func (e *Engine) CreateRuleContext(ctx context.Context, r Rule) (Rule, error) {
	r.Workspace = workspacectx.From(ctx)
	r.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	enabled := 0
	if r.Enabled {
		enabled = 1
	}
	query := `INSERT INTO chaos_rules
		(workspace, namespace, provider, service, path_pattern, latency_ms, error_rate,
		 error_status, error_body, enabled, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	args := []any{r.Workspace, r.Namespace, r.Provider, r.Service, r.PathPattern,
		r.LatencyMS, r.ErrorRate, r.ErrorStatus, r.ErrorBody, enabled, r.CreatedAt}
	if e.store.Dialect() == db.DialectPostgres {
		// lib/pq deliberately does not implement LastInsertId. RETURNING keeps
		// the create response addressable on PostgreSQL just as it is on SQLite.
		if err := e.store.DB().QueryRowContext(ctx,
			e.store.Rebind(query+` RETURNING id`), args...).Scan(&r.ID); err != nil {
			return Rule{}, fmt.Errorf("chaos: create rule: %w", err)
		}
	} else {
		res, err := e.store.DB().ExecContext(ctx, e.store.Rebind(query), args...)
		if err != nil {
			return Rule{}, fmt.Errorf("chaos: create rule: %w", err)
		}
		r.ID, err = res.LastInsertId()
		if err != nil {
			return Rule{}, fmt.Errorf("chaos: read created rule id: %w", err)
		}
	}
	e.invalidateCache()
	e.notify(ctx, cluster.TopicChaosRules, map[string]any{"operation": "create", "id": r.ID})
	return r, nil
}

// GetRule fetches one rule by id.
func (e *Engine) GetRule(id int64) (Rule, error) {
	return e.GetRuleContext(context.Background(), id)
}

func (e *Engine) GetRuleContext(ctx context.Context, id int64) (Rule, error) {
	row := e.store.DB().QueryRow(e.store.Rebind(`SELECT id, workspace, namespace, provider,
		service, path_pattern, latency_ms, error_rate, error_status, error_body,
		enabled, COALESCE(created_at, '') FROM chaos_rules WHERE workspace = ? AND id = ?`),
		workspacectx.From(ctx), id)
	r, err := scanRule(row)
	if err == sql.ErrNoRows {
		return Rule{}, fmt.Errorf("chaos: rule %d not found", id)
	}
	return r, err
}

// UpdateRule replaces the mutable fields of rule id with r's values.
func (e *Engine) UpdateRule(id int64, r Rule) error {
	return e.UpdateRuleContext(context.Background(), id, r)
}

func (e *Engine) UpdateRuleContext(ctx context.Context, id int64, r Rule) error {
	enabled := 0
	if r.Enabled {
		enabled = 1
	}
	res, err := e.store.DB().Exec(e.store.Rebind(`UPDATE chaos_rules SET
		namespace = ?, provider = ?, service = ?, path_pattern = ?,
		latency_ms = ?, error_rate = ?, error_status = ?, error_body = ?,
		enabled = ? WHERE workspace = ? AND id = ?`),
		r.Namespace, r.Provider, r.Service, r.PathPattern, r.LatencyMS,
		r.ErrorRate, r.ErrorStatus, r.ErrorBody, enabled, workspacectx.From(ctx), id)
	if err != nil {
		return fmt.Errorf("chaos: update rule %d: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("chaos: rule %d not found", id)
	}
	e.invalidateCache()
	e.notify(ctx, cluster.TopicChaosRules, map[string]any{"operation": "update", "id": id})
	return nil
}

// DeleteRule removes rule id.
func (e *Engine) DeleteRule(id int64) error {
	return e.DeleteRuleContext(context.Background(), id)
}

func (e *Engine) DeleteRuleContext(ctx context.Context, id int64) error {
	res, err := e.store.DB().Exec(e.store.Rebind(
		`DELETE FROM chaos_rules WHERE workspace = ? AND id = ?`), workspacectx.From(ctx), id)
	if err != nil {
		return fmt.Errorf("chaos: delete rule %d: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("chaos: rule %d not found", id)
	}
	e.invalidateCache()
	e.notify(ctx, cluster.TopicChaosRules, map[string]any{"operation": "delete", "id": id})
	return nil
}

// --- matching -------------------------------------------------------------

// matchRequest describes one resolved provider call for rule matching.
type matchRequest struct {
	Workspace string
	Namespace string // X-Nimbus-Namespace header ("" = unscoped request)
	Provider  string
	Service   string
	Path      string
}

// matches reports whether r applies to req: every non-empty matcher field
// must match (namespace exactly, provider/service exactly, path_pattern
// exactly or as a prefix when it ends in "*"). The global namespace ("")
// matches every request.
func (r Rule) matches(req matchRequest) bool {
	if r.Workspace != req.Workspace {
		return false
	}
	if r.Namespace != "" && r.Namespace != req.Namespace {
		return false
	}
	if r.Provider != "" && r.Provider != req.Provider {
		return false
	}
	if r.Service != "" && r.Service != req.Service {
		return false
	}
	if r.PathPattern != "" && !pathMatches(r.PathPattern, req.Path) {
		return false
	}
	return true
}

// pathMatches: exact match, or prefix match when pattern ends in "*".
func pathMatches(pattern, path string) bool {
	if len(pattern) > 0 && pattern[len(pattern)-1] == '*' {
		return len(path) >= len(pattern)-1 && path[:len(pattern)-1] == pattern[:len(pattern)-1]
	}
	return path == pattern
}

// specificity ranks matching rules; the higher score wins. Weights make an
// exact namespace match most specific, then service, then path, then
// provider — so a service-scoped rule beats a provider-wide or global rule.
// Ties break on the longer path pattern, then the lower id (oldest rule).
func (r Rule) specificity() int {
	score := 0
	if r.Namespace != "" {
		score += 8
	}
	if r.Service != "" {
		score += 4
	}
	if r.PathPattern != "" {
		score += 2
	}
	if r.Provider != "" {
		score += 1
	}
	return score
}

// match returns the most-specific enabled rule for req, or nil.
func (e *Engine) match(req matchRequest) *Rule {
	if req.Workspace == "" {
		req.Workspace = workspacectx.DefaultName
	}
	rules := e.cachedRules()
	var best *Rule
	for i := range rules {
		r := &rules[i]
		if !r.matches(req) {
			continue
		}
		if best == nil ||
			r.specificity() > best.specificity() ||
			(r.specificity() == best.specificity() &&
				(len(r.PathPattern) > len(best.PathPattern) ||
					(len(r.PathPattern) == len(best.PathPattern) && r.ID < best.ID))) {
			best = r
		}
	}
	return best
}

// cachedRules returns the enabled rules, refreshing the cache when older
// than the 1s TTL. With no rules configured this is one mutex + one slice
// length check per call.
func (e *Engine) cachedRules() []Rule {
	e.mu.Lock()
	defer e.mu.Unlock()
	if time.Since(e.rulesLoaded) < time.Second {
		return e.rules
	}
	rows, err := e.store.DB().Query(`SELECT id, workspace, namespace, provider, service,
		path_pattern, latency_ms, error_rate, error_status, error_body, enabled,
		COALESCE(created_at, '') FROM chaos_rules WHERE enabled = 1 ORDER BY id`)
	if err != nil {
		// On a transient read error keep serving the stale cache.
		return e.rules
	}
	defer rows.Close()
	rules := []Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return e.rules
		}
		rules = append(rules, r)
	}
	e.rules = rules
	e.rulesLoaded = time.Now()
	return e.rules
}

func (e *Engine) invalidateCache() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rulesLoaded = time.Time{}
}
