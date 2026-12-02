// Package sessions owns persisted, workspace-local test-run sessions and
// their evidence snapshots. Provider/admin request records already carry the
// X-Nimbus-Session value; this package gives that correlation ID a lifecycle,
// retention policy, topology baseline/final state, and export surface.
package sessions

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const DefaultRetention = 7 * 24 * time.Hour

var (
	ErrNotFound          = errors.New("test session not found")
	ErrInvalidTransition = errors.New("invalid test session status transition")
	sessionIDPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

const migrationName = "sessions/001_test_sessions"

// Migrations returns the cross-dialect test-session schema. Snapshot JSON is
// deliberately stored alongside the session so completed evidence remains
// stable even after the live workspace changes.
func Migrations() []db.Migration {
	return []db.Migration{{
		Name: migrationName,
		SQL: `
CREATE TABLE IF NOT EXISTS test_sessions (
  workspace TEXT NOT NULL,
  id TEXT NOT NULL,
  name TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'running',
  source TEXT NOT NULL DEFAULT '',
  ref TEXT NOT NULL DEFAULT '',
  commit_sha TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL DEFAULT '',
  started_at TEXT NOT NULL,
  ended_at TEXT NOT NULL DEFAULT '',
  expires_at TEXT NOT NULL,
  exit_code INTEGER,
  summary TEXT NOT NULL DEFAULT '',
  metadata TEXT NOT NULL DEFAULT '{}',
  baseline_resources TEXT NOT NULL DEFAULT '[]',
  baseline_links TEXT NOT NULL DEFAULT '[]',
  final_resources TEXT NOT NULL DEFAULT '[]',
  final_links TEXT NOT NULL DEFAULT '[]',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (workspace, id),
  FOREIGN KEY (workspace) REFERENCES workspaces(name) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_test_sessions_workspace_started
  ON test_sessions(workspace, started_at);
CREATE INDEX IF NOT EXISTS idx_test_sessions_workspace_status
  ON test_sessions(workspace, status, expires_at);
`,
	}}
}

type Session struct {
	Workspace             string         `json:"workspace"`
	ID                    string         `json:"id"`
	Name                  string         `json:"name"`
	Status                string         `json:"status"`
	Source                string         `json:"source,omitempty"`
	Ref                   string         `json:"ref,omitempty"`
	CommitSHA             string         `json:"commit_sha,omitempty"`
	CreatedBy             string         `json:"created_by,omitempty"`
	StartedAt             string         `json:"started_at"`
	EndedAt               string         `json:"ended_at,omitempty"`
	ExpiresAt             string         `json:"expires_at"`
	ExitCode              *int           `json:"exit_code,omitempty"`
	Summary               string         `json:"summary,omitempty"`
	Metadata              map[string]any `json:"metadata"`
	BaselineResourceCount int            `json:"baseline_resource_count"`
	FinalResourceCount    int            `json:"final_resource_count"`
	RequestCount          int            `json:"request_count"`
	AuditCount            int            `json:"audit_count"`
	CreatedAt             string         `json:"created_at"`
	UpdatedAt             string         `json:"updated_at"`

	baselineResources []db.Resource
	baselineLinks     []db.Link
	finalResources    []db.Resource
	finalLinks        []db.Link
}

type CreateInput struct {
	ID               string          `json:"id,omitempty"`
	Name             string          `json:"name"`
	Status           string          `json:"status,omitempty"`
	Source           string          `json:"source,omitempty"`
	Ref              string          `json:"ref,omitempty"`
	CommitSHA        string          `json:"commit_sha,omitempty"`
	RetentionSeconds int64           `json:"retention_s,omitempty"`
	Metadata         json.RawMessage `json:"metadata,omitempty"`
}

type UpdateInput struct {
	Status   string `json:"status"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Summary  string `json:"summary,omitempty"`
}

type ResourceChange struct {
	Before db.Resource `json:"before"`
	After  db.Resource `json:"after"`
}

type TopologySnapshot struct {
	Resources []db.Resource `json:"resources"`
	Links     []db.Link     `json:"links"`
}

type TopologyDiff struct {
	AddedResources   []db.Resource    `json:"added_resources"`
	RemovedResources []db.Resource    `json:"removed_resources"`
	ChangedResources []ResourceChange `json:"changed_resources"`
	AddedLinks       []db.Link        `json:"added_links"`
	RemovedLinks     []db.Link        `json:"removed_links"`
}

type Topology struct {
	SessionID string           `json:"session_id"`
	Status    string           `json:"status"`
	Baseline  TopologySnapshot `json:"baseline"`
	Final     TopologySnapshot `json:"final"`
	Diff      TopologyDiff     `json:"diff"`
}

type Manager struct {
	store     *db.Store
	retention time.Duration
	now       func() time.Time
}

func New(store *db.Store) *Manager {
	retention := DefaultRetention
	if raw := strings.TrimSpace(os.Getenv("NIMBUS_SESSION_RETENTION")); raw != "" {
		if parsed, err := time.ParseDuration(raw); err == nil && parsed > 0 {
			retention = parsed
		}
	}
	return &Manager{store: store, retention: retention, now: time.Now}
}

func (m *Manager) currentTime() time.Time { return m.now().UTC() }

func validStatus(status string) bool {
	switch status {
	case "queued", "running", "passed", "failed", "canceled":
		return true
	default:
		return false
	}
}

func terminal(status string) bool {
	return status == "passed" || status == "failed" || status == "canceled"
}

func transitionAllowed(from, to string) bool {
	if from == to {
		return true
	}
	switch from {
	case "queued":
		return to == "running" || to == "canceled"
	case "running":
		return terminal(to)
	default:
		return false
	}
}

func newID() string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return "ses_" + hex.EncodeToString(raw[:])
	}
	return fmt.Sprintf("ses_%d", time.Now().UnixNano())
}

func normalizeMetadata(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "{}", nil
	}
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil || value == nil {
		return "", errors.New("metadata must be a JSON object")
	}
	encoded, _ := json.Marshal(value)
	return string(encoded), nil
}

func (m *Manager) snapshot(ctx context.Context) (TopologySnapshot, error) {
	resources, err := m.store.ListResourcesContext(ctx, "", "")
	if err != nil {
		return TopologySnapshot{}, err
	}
	links, err := m.store.ListLinksContext(ctx)
	if err != nil {
		return TopologySnapshot{}, err
	}
	if resources == nil {
		resources = []db.Resource{}
	}
	if links == nil {
		links = []db.Link{}
	}
	return TopologySnapshot{Resources: resources, Links: links}, nil
}

func encodeSnapshot(snapshot TopologySnapshot) (string, string, error) {
	resources, err := json.Marshal(snapshot.Resources)
	if err != nil {
		return "", "", err
	}
	links, err := json.Marshal(snapshot.Links)
	if err != nil {
		return "", "", err
	}
	return string(resources), string(links), nil
}

func (m *Manager) Create(ctx context.Context, input CreateInput) (*Session, error) {
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" {
		return nil, errors.New("name is required")
	}
	if input.ID == "" {
		input.ID = newID()
	}
	if !sessionIDPattern.MatchString(input.ID) {
		return nil, errors.New("id must be 1-128 URL-safe characters")
	}
	if input.Status == "" {
		input.Status = "running"
	}
	if input.Status != "queued" && input.Status != "running" {
		return nil, errors.New("initial status must be queued or running")
	}
	metadata, err := normalizeMetadata(input.Metadata)
	if err != nil {
		return nil, err
	}
	baseline, err := m.snapshot(ctx)
	if err != nil {
		return nil, fmt.Errorf("capture session baseline: %w", err)
	}
	baselineResources, baselineLinks, err := encodeSnapshot(baseline)
	if err != nil {
		return nil, err
	}
	retention := m.retention
	if input.RetentionSeconds > 0 {
		retention = time.Duration(input.RetentionSeconds) * time.Second
	}
	now := m.currentTime()
	identity, _ := workspacectx.IdentityFrom(ctx)
	workspace := workspacectx.From(ctx)
	_, err = m.store.DB().Exec(m.store.Rebind(`INSERT INTO test_sessions
		(workspace,id,name,status,source,ref,commit_sha,created_by,started_at,ended_at,expires_at,exit_code,summary,metadata,
		 baseline_resources,baseline_links,final_resources,final_links,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`),
		workspace, input.ID, input.Name, input.Status, strings.TrimSpace(input.Source), strings.TrimSpace(input.Ref),
		strings.TrimSpace(input.CommitSHA), identity.Principal, now.Format(time.RFC3339Nano), "",
		now.Add(retention).Format(time.RFC3339Nano), nil, "", metadata,
		baselineResources, baselineLinks, "[]", "[]", now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") || strings.Contains(strings.ToLower(err.Error()), "duplicate") {
			return nil, fmt.Errorf("session %q already exists", input.ID)
		}
		return nil, err
	}
	return m.Get(ctx, input.ID)
}

const sessionSelect = `SELECT s.workspace,s.id,s.name,s.status,s.source,s.ref,s.commit_sha,s.created_by,
	s.started_at,s.ended_at,s.expires_at,s.exit_code,s.summary,s.metadata,
	s.baseline_resources,s.baseline_links,s.final_resources,s.final_links,s.created_at,s.updated_at,
	(SELECT COUNT(*) FROM api_requests r WHERE r.workspace=s.workspace AND r.session_id=s.id),
	(SELECT COUNT(*) FROM audit_logs a WHERE a.workspace=s.workspace AND a.session_id=s.id)
	FROM test_sessions s`

func (m *Manager) Get(ctx context.Context, id string) (*Session, error) {
	row := m.store.DB().QueryRow(m.store.Rebind(sessionSelect+` WHERE s.workspace=? AND s.id=?`), workspacectx.From(ctx), id)
	session, err := scanSession(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return session, err
}

func (m *Manager) List(ctx context.Context, status string, limit, offset int) ([]Session, error) {
	if status != "" && !validStatus(status) {
		return nil, errors.New("invalid status")
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	if offset < 0 {
		offset = 0
	}
	query := sessionSelect + ` WHERE s.workspace=?`
	args := []any{workspacectx.From(ctx)}
	if status != "" {
		query += ` AND s.status=?`
		args = append(args, status)
	}
	query += ` ORDER BY s.started_at DESC,s.id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := m.store.DB().Query(m.store.Rebind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		session, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *session)
	}
	return out, rows.Err()
}

type scanner interface{ Scan(...any) error }

func scanSession(row scanner) (*Session, error) {
	var session Session
	var exitCode sql.NullInt64
	var metadata, baselineResources, baselineLinks, finalResources, finalLinks string
	err := row.Scan(&session.Workspace, &session.ID, &session.Name, &session.Status, &session.Source, &session.Ref,
		&session.CommitSHA, &session.CreatedBy, &session.StartedAt, &session.EndedAt, &session.ExpiresAt, &exitCode,
		&session.Summary, &metadata, &baselineResources, &baselineLinks, &finalResources, &finalLinks,
		&session.CreatedAt, &session.UpdatedAt, &session.RequestCount, &session.AuditCount)
	if err != nil {
		return nil, err
	}
	if exitCode.Valid {
		value := int(exitCode.Int64)
		session.ExitCode = &value
	}
	session.Metadata = map[string]any{}
	_ = json.Unmarshal([]byte(metadata), &session.Metadata)
	_ = json.Unmarshal([]byte(baselineResources), &session.baselineResources)
	_ = json.Unmarshal([]byte(baselineLinks), &session.baselineLinks)
	_ = json.Unmarshal([]byte(finalResources), &session.finalResources)
	_ = json.Unmarshal([]byte(finalLinks), &session.finalLinks)
	if session.baselineResources == nil {
		session.baselineResources = []db.Resource{}
	}
	if session.baselineLinks == nil {
		session.baselineLinks = []db.Link{}
	}
	if session.finalResources == nil {
		session.finalResources = []db.Resource{}
	}
	if session.finalLinks == nil {
		session.finalLinks = []db.Link{}
	}
	session.BaselineResourceCount = len(session.baselineResources)
	session.FinalResourceCount = len(session.finalResources)
	return &session, nil
}

func (m *Manager) Update(ctx context.Context, id string, input UpdateInput) (*Session, error) {
	current, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !validStatus(input.Status) {
		return nil, errors.New("status must be queued, running, passed, failed, or canceled")
	}
	if !transitionAllowed(current.Status, input.Status) {
		return nil, fmt.Errorf("%w: %s to %s", ErrInvalidTransition, current.Status, input.Status)
	}
	endedAt := current.EndedAt
	finalResources := current.finalResources
	finalLinks := current.finalLinks
	if terminal(input.Status) && !terminal(current.Status) {
		final, err := m.snapshot(ctx)
		if err != nil {
			return nil, fmt.Errorf("capture session final topology: %w", err)
		}
		finalResources = final.Resources
		finalLinks = final.Links
		endedAt = m.currentTime().Format(time.RFC3339Nano)
	}
	finalResourceJSON, finalLinkJSON, err := encodeSnapshot(TopologySnapshot{Resources: finalResources, Links: finalLinks})
	if err != nil {
		return nil, err
	}
	var exit any
	if current.ExitCode != nil {
		exit = *current.ExitCode
	}
	if input.ExitCode != nil {
		exit = *input.ExitCode
	}
	summary := current.Summary
	if input.Summary != "" {
		summary = input.Summary
	}
	result, err := m.store.DB().Exec(m.store.Rebind(`UPDATE test_sessions SET status=?,ended_at=?,exit_code=?,summary=?,
		final_resources=?,final_links=?,updated_at=? WHERE workspace=? AND id=?`),
		input.Status, endedAt, exit, summary, finalResourceJSON, finalLinkJSON, m.currentTime().Format(time.RFC3339Nano),
		workspacectx.From(ctx), id)
	if err != nil {
		return nil, err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return nil, ErrNotFound
	}
	return m.Get(ctx, id)
}

func (m *Manager) Delete(ctx context.Context, id string) error {
	tx, err := m.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	workspace := workspacectx.From(ctx)
	for _, statement := range []string{
		`DELETE FROM api_requests WHERE workspace=? AND session_id=?`,
		`DELETE FROM audit_logs WHERE workspace=? AND session_id=?`,
	} {
		if _, err := tx.Exec(m.store.Rebind(statement), workspace, id); err != nil {
			tx.Rollback()
			return err
		}
	}
	result, err := tx.Exec(m.store.Rebind(`DELETE FROM test_sessions WHERE workspace=? AND id=?`), workspace, id)
	if err != nil {
		tx.Rollback()
		return err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		tx.Rollback()
		return ErrNotFound
	}
	return tx.Commit()
}

func (m *Manager) Cleanup(ctx context.Context) (int, error) {
	workspace := workspacectx.From(ctx)
	rows, err := m.store.DB().QueryContext(ctx, m.store.Rebind(`SELECT id FROM test_sessions WHERE workspace=? AND expires_at<=? ORDER BY id`),
		workspace, m.currentTime().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err := m.Delete(ctx, id); err != nil && !errors.Is(err, ErrNotFound) {
			return 0, err
		}
	}
	return len(ids), nil
}

func (m *Manager) Topology(ctx context.Context, id string) (*Topology, error) {
	session, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	final := TopologySnapshot{Resources: session.finalResources, Links: session.finalLinks}
	if !terminal(session.Status) {
		final, err = m.snapshot(ctx)
		if err != nil {
			return nil, err
		}
	}
	baseline := TopologySnapshot{Resources: session.baselineResources, Links: session.baselineLinks}
	return &Topology{SessionID: id, Status: session.Status, Baseline: baseline, Final: final, Diff: diffTopology(baseline, final)}, nil
}

func diffTopology(before, after TopologySnapshot) TopologyDiff {
	diff := TopologyDiff{
		AddedResources: []db.Resource{}, RemovedResources: []db.Resource{}, ChangedResources: []ResourceChange{},
		AddedLinks: []db.Link{}, RemovedLinks: []db.Link{},
	}
	beforeResources := map[string]db.Resource{}
	afterResources := map[string]db.Resource{}
	for _, resource := range before.Resources {
		beforeResources[resource.ID] = resource
	}
	for _, resource := range after.Resources {
		afterResources[resource.ID] = resource
		old, exists := beforeResources[resource.ID]
		if !exists {
			diff.AddedResources = append(diff.AddedResources, resource)
		} else if old != resource {
			diff.ChangedResources = append(diff.ChangedResources, ResourceChange{Before: old, After: resource})
		}
	}
	for _, resource := range before.Resources {
		if _, exists := afterResources[resource.ID]; !exists {
			diff.RemovedResources = append(diff.RemovedResources, resource)
		}
	}
	key := func(link db.Link) string { return link.FromID + "\x00" + link.ToID + "\x00" + link.LinkType }
	beforeLinks := map[string]db.Link{}
	afterLinks := map[string]db.Link{}
	for _, link := range before.Links {
		beforeLinks[key(link)] = link
	}
	for _, link := range after.Links {
		afterLinks[key(link)] = link
		if _, exists := beforeLinks[key(link)]; !exists {
			diff.AddedLinks = append(diff.AddedLinks, link)
		}
	}
	for _, link := range before.Links {
		if _, exists := afterLinks[key(link)]; !exists {
			diff.RemovedLinks = append(diff.RemovedLinks, link)
		}
	}
	return diff
}
