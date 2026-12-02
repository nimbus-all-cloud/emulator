package fidelity

import (
	"encoding/json"

	"github.com/nimbus-all-cloud/emulator/pkg/sanitize"
)

type Capture struct {
	ID                 string   `json:"id,omitempty"`
	Workspace          string   `json:"workspace,omitempty"`
	Name               string   `json:"name"`
	Description        string   `json:"description,omitempty"`
	Status             string   `json:"status"`
	Source             string   `json:"source"`
	Provider           string   `json:"provider,omitempty"`
	Service            string   `json:"service,omitempty"`
	Method             string   `json:"method,omitempty"`
	PathPattern        string   `json:"path_pattern,omitempty"`
	IgnoreJSONPaths    []string `json:"ignore_json_paths"`
	UnorderedJSONPaths []string `json:"unordered_json_paths"`
	CreatedBy          string   `json:"created_by,omitempty"`
	StartedAt          string   `json:"started_at"`
	StoppedAt          string   `json:"stopped_at,omitempty"`
	UpdatedAt          string   `json:"updated_at"`
	InteractionCount   int      `json:"interaction_count"`
}

type CaptureInput struct {
	Name               string   `json:"name"`
	Description        string   `json:"description"`
	Source             string   `json:"source"`
	Provider           string   `json:"provider"`
	Service            string   `json:"service"`
	Method             string   `json:"method"`
	PathPattern        string   `json:"path_pattern"`
	IgnoreJSONPaths    []string `json:"ignore_json_paths"`
	UnorderedJSONPaths []string `json:"unordered_json_paths"`
}

type Interaction struct {
	ID              int64               `json:"id,omitempty"`
	Workspace       string              `json:"workspace,omitempty"`
	CaptureID       string              `json:"capture_id,omitempty"`
	Sequence        int                 `json:"sequence"`
	Source          string              `json:"source"`
	Provider        string              `json:"provider"`
	Service         string              `json:"service"`
	Method          string              `json:"method"`
	Path            string              `json:"path"`
	Query           string              `json:"query,omitempty"`
	RequestHeaders  map[string][]string `json:"request_headers"`
	Request         sanitize.Payload    `json:"request"`
	ResponseStatus  int                 `json:"response_status"`
	ResponseHeaders map[string][]string `json:"response_headers"`
	Response        sanitize.Payload    `json:"response"`
	DurationMS      int64               `json:"duration_ms"`
	CapturedAt      string              `json:"captured_at"`
}

type Cassette struct {
	Format       string        `json:"format"`
	ExportedAt   string        `json:"exported_at"`
	Capture      Capture       `json:"capture"`
	Interactions []Interaction `json:"interactions"`
}

type ReplayInput struct {
	Isolated        *bool  `json:"isolated"`
	TargetWorkspace string `json:"target_workspace"`
}

type ReplayRun struct {
	ID              string `json:"id"`
	Workspace       string `json:"workspace"`
	CaptureID       string `json:"capture_id"`
	Status          string `json:"status"`
	Isolated        bool   `json:"isolated"`
	TargetWorkspace string `json:"target_workspace,omitempty"`
	Total           int    `json:"total"`
	Matched         int    `json:"matched"`
	Mismatched      int    `json:"mismatched"`
	Skipped         int    `json:"skipped"`
	Errors          int    `json:"errors"`
	StartedBy       string `json:"started_by,omitempty"`
	StartedAt       string `json:"started_at"`
	CompletedAt     string `json:"completed_at,omitempty"`
	Error           string `json:"error,omitempty"`
}

type Fixture struct {
	ID               string          `json:"id"`
	Workspace        string          `json:"workspace"`
	Name             string          `json:"name"`
	RunID            string          `json:"run_id"`
	CaptureID        string          `json:"capture_id"`
	Format           string          `json:"format"`
	InteractionCount int             `json:"interaction_count"`
	ReviewedBy       string          `json:"reviewed_by"`
	Document         json.RawMessage `json:"document,omitempty"`
	CreatedAt        string          `json:"created_at"`
}

type FixtureInput struct {
	Name     string `json:"name"`
	Reviewed bool   `json:"reviewed"`
}

type FixtureSource struct {
	CaptureID   string `json:"capture_id"`
	ReplayID    string `json:"replay_id"`
	CaptureName string `json:"capture_name"`
}

type FixtureCapture struct {
	Name               string   `json:"name"`
	Description        string   `json:"description,omitempty"`
	Source             string   `json:"source"`
	Provider           string   `json:"provider,omitempty"`
	Service            string   `json:"service,omitempty"`
	Method             string   `json:"method,omitempty"`
	PathPattern        string   `json:"path_pattern,omitempty"`
	IgnoreJSONPaths    []string `json:"ignore_json_paths"`
	UnorderedJSONPaths []string `json:"unordered_json_paths"`
}

type FixtureInteraction struct {
	Sequence        int                 `json:"sequence"`
	Source          string              `json:"source"`
	Provider        string              `json:"provider"`
	Service         string              `json:"service"`
	Method          string              `json:"method"`
	Path            string              `json:"path"`
	Query           string              `json:"query,omitempty"`
	RequestHeaders  map[string][]string `json:"request_headers"`
	Request         sanitize.Payload    `json:"request"`
	ResponseStatus  int                 `json:"response_status"`
	ResponseHeaders map[string][]string `json:"response_headers"`
	Response        sanitize.Payload    `json:"response"`
}

type ConformanceFixture struct {
	Format       string               `json:"format"`
	Source       FixtureSource        `json:"source"`
	Capture      FixtureCapture       `json:"capture"`
	Interactions []FixtureInteraction `json:"interactions"`
}

type Difference struct {
	Path     string `json:"path"`
	Kind     string `json:"kind"`
	Expected any    `json:"expected,omitempty"`
	Actual   any    `json:"actual,omitempty"`
}

type ReplayDiff struct {
	ID             int64        `json:"id"`
	Workspace      string       `json:"workspace,omitempty"`
	RunID          string       `json:"run_id,omitempty"`
	InteractionID  int64        `json:"interaction_id"`
	Sequence       int          `json:"sequence"`
	Outcome        string       `json:"outcome"`
	ExpectedStatus int          `json:"expected_status"`
	ActualStatus   int          `json:"actual_status"`
	ExpectedSHA256 string       `json:"expected_sha256,omitempty"`
	ActualSHA256   string       `json:"actual_sha256,omitempty"`
	Differences    []Difference `json:"differences"`
	LatencyMS      int64        `json:"latency_ms"`
	Error          string       `json:"error,omitempty"`
	CreatedAt      string       `json:"created_at"`
}

type ReplicationSource struct {
	ID                      string `json:"id"`
	Workspace               string `json:"workspace"`
	Name                    string `json:"name"`
	Provider                string `json:"provider,omitempty"`
	Mode                    string `json:"mode"`
	URL                     string `json:"url,omitempty"`
	AuthorizationEnv        string `json:"authorization_env,omitempty"`
	AuthorizationConfigured bool   `json:"authorization_configured"`
	IntervalSeconds         int    `json:"interval_seconds"`
	Prune                   bool   `json:"prune"`
	ConflictPolicy          string `json:"conflict_policy"`
	Enabled                 bool   `json:"enabled"`
	Attempts                int    `json:"attempts"`
	NextSyncAt              string `json:"next_sync_at,omitempty"`
	LastError               string `json:"last_error,omitempty"`
	LastStatus              string `json:"last_status,omitempty"`
	LastSyncedAt            string `json:"last_synced_at,omitempty"`
	CreatedBy               string `json:"created_by,omitempty"`
	CreatedAt               string `json:"created_at"`
	UpdatedAt               string `json:"updated_at"`
}

type ReplicationSourceInput struct {
	Name             string `json:"name"`
	Provider         string `json:"provider"`
	Mode             string `json:"mode"`
	URL              string `json:"url"`
	AuthorizationEnv string `json:"authorization_env"`
	IntervalSeconds  int    `json:"interval_seconds"`
	Prune            bool   `json:"prune"`
	ConflictPolicy   string `json:"conflict_policy"`
	Enabled          *bool  `json:"enabled"`
}

type InventoryResource struct {
	ExternalID string         `json:"external_id"`
	Provider   string         `json:"provider"`
	Service    string         `json:"service"`
	Type       string         `json:"type"`
	Name       string         `json:"name"`
	Region     string         `json:"region,omitempty"`
	Attributes map[string]any `json:"attributes"`
}

type Inventory struct {
	Format      string              `json:"format"`
	GeneratedAt string              `json:"generated_at,omitempty"`
	Resources   []InventoryResource `json:"resources"`
}

type ReplicationItemError struct {
	ExternalID string `json:"external_id,omitempty"`
	ResourceID string `json:"resource_id,omitempty"`
	Error      string `json:"error"`
}

type ReplicationRun struct {
	ID           int64                  `json:"id"`
	Workspace    string                 `json:"workspace"`
	SourceID     string                 `json:"source_id"`
	Status       string                 `json:"status"`
	Discovered   int                    `json:"discovered"`
	Imported     int                    `json:"imported"`
	Updated      int                    `json:"updated"`
	Skipped      int                    `json:"skipped"`
	Conflicted   int                    `json:"conflicted"`
	RegistryOnly int                    `json:"registry_only"`
	Pruned       int                    `json:"pruned"`
	Errors       int                    `json:"errors"`
	ErrorItems   []ReplicationItemError `json:"error_items"`
	StartedBy    string                 `json:"started_by,omitempty"`
	StartedAt    string                 `json:"started_at"`
	CompletedAt  string                 `json:"completed_at"`
}
