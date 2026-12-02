package licensing

import (
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// EnvEnforcement selects the commercial feature-gate behavior.
const EnvEnforcement = "NIMBUS_LICENSE_ENFORCEMENT"

// Mode controls whether entitlement failures are ignored, surfaced as
// warnings, or rejected. Off is the backward-compatible default.
type Mode string

const (
	ModeOff     Mode = "off"
	ModeWarn    Mode = "warn"
	ModeEnforce Mode = "enforce"
)

// State is the evaluated state of the configured license at request time.
type State string

const (
	StateCommunity State = "community"
	StateActive    State = "active"
	StateGrace     State = "grace"
	StateExpired   State = "expired"
	StateInvalid   State = "invalid"
)

// Feature names the commercial capability groups used by HTTP, deployment,
// and packaging boundaries. The cloud emulator provider surface is
// intentionally absent: Community always retains it.
type Feature string

const (
	FeatureWorkspaces    Feature = "team.workspaces"
	FeaturePods          Feature = "team.state_pods"
	FeatureChaos         Feature = "team.chaos"
	FeatureSessions      Feature = "team.sessions_previews"
	FeatureObservability Feature = "team.observability"
	FeatureEvents        Feature = "team.events_webhooks"
	FeatureMocks         Feature = "team.openapi_mocks"
	FeatureIdentity      Feature = "enterprise.identity_directory"
	FeatureGovernance    Feature = "enterprise.governance"
	FeatureFidelity      Feature = "enterprise.fidelity_replication"
	FeatureHA            Feature = "enterprise.ha"
	FeatureOperator      Feature = "enterprise.operator"
	FeatureAirgap        Feature = "enterprise.airgap"
)

var knownFeatures = []Feature{
	FeatureWorkspaces, FeaturePods, FeatureChaos, FeatureSessions,
	FeatureObservability, FeatureEvents, FeatureMocks,
	FeatureIdentity, FeatureGovernance, FeatureFidelity,
	FeatureHA, FeatureOperator, FeatureAirgap,
}

// ValidFeature reports whether feature is understood by this build.
func ValidFeature(feature Feature) bool {
	for _, candidate := range knownFeatures {
		if feature == candidate {
			return true
		}
	}
	return false
}

// DefaultFeatures returns the stable entitlement set for a tier.
func DefaultFeatures(tier Tier) []Feature {
	out := []Feature{}
	switch tier {
	case TierTeam:
		out = append(out, FeatureWorkspaces, FeaturePods, FeatureChaos,
			FeatureSessions, FeatureObservability, FeatureEvents, FeatureMocks)
	case TierEnterprise:
		out = append(out, knownFeatures...)
	}
	return append([]Feature{}, out...)
}

// ParseMode validates the operator setting. Empty means off.
func ParseMode(raw string) (Mode, error) {
	switch mode := Mode(strings.ToLower(strings.TrimSpace(raw))); mode {
	case "", ModeOff:
		return ModeOff, nil
	case ModeWarn, ModeEnforce:
		return mode, nil
	default:
		return ModeOff, fmt.Errorf("%s must be off, warn, or enforce (got %q)", EnvEnforcement, raw)
	}
}

// Status is returned by GET /api/v1/license and used by the dashboard.
type Status struct {
	Tier             Tier      `json:"tier"`
	Subject          string    `json:"subject"`
	LicenseID        string    `json:"license_id,omitempty"`
	IssuedAt         string    `json:"issued_at,omitempty"`
	ExpiresAt        string    `json:"expires_at,omitempty"`
	GraceEndsAt      string    `json:"grace_ends_at,omitempty"`
	OfflineGraceDays int       `json:"offline_grace_days"`
	MaxWorkspaces    int       `json:"max_workspaces"`
	Valid            bool      `json:"valid"`
	State            State     `json:"state"`
	Enforcement      Mode      `json:"enforcement"`
	ReadOnly         bool      `json:"read_only"`
	Features         []Feature `json:"features"`
	Configured       bool      `json:"configured"`
	Error            string    `json:"error,omitempty"`
}

// Decision is the result of an entitlement check.
type Decision struct {
	Allowed bool
	Warn    bool
	Feature Feature
	Status  Status
	Code    string
	Message string
}

// Enforcer owns the immutable signed payload and evaluates it against wall
// time for each request. It contains no network client and never phones home.
type Enforcer struct {
	mu         sync.RWMutex
	license    *License
	mode       Mode
	configured bool
	loadErr    error
	now        func() time.Time
}

// NewEnforcer constructs a policy evaluator. A nil license becomes the
// implicit Community license.
func NewEnforcer(license *License, mode Mode, configured bool, loadErr error) *Enforcer {
	if license == nil {
		license = Community()
	}
	return &Enforcer{license: license, mode: mode, configured: configured, loadErr: loadErr, now: NowFunc}
}

// EnforcerFromEnv loads the configured file and mode. Invalid mode is an
// error because silently weakening an explicitly requested gate is unsafe.
func EnforcerFromEnv() (*Enforcer, error) {
	mode, err := ParseMode(os.Getenv(EnvEnforcement))
	if err != nil {
		return nil, err
	}
	configured := strings.TrimSpace(os.Getenv(EnvFile)) != ""
	license, loadErr := LoadFromEnv()
	return NewEnforcer(license, mode, configured, loadErr), loadErr
}

// SetNow replaces the clock for deterministic package tests.
func (e *Enforcer) SetNow(now func() time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = now
}

func (e *Enforcer) snapshot() (*License, Mode, bool, error, time.Time) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	now := e.now
	if now == nil {
		now = NowFunc
	}
	current := now().UTC()
	return e.license.SnapshotAt(current), e.mode, e.configured, e.loadErr, current
}

// Status evaluates license state without mutating persistent state.
func (e *Enforcer) Status() Status {
	license, mode, configured, loadErr, _ := e.snapshot()
	state := StateActive
	switch {
	case loadErr != nil:
		state = StateInvalid
	case !configured && license.Payload.Tier == TierCommunity:
		state = StateCommunity
	case license.Grace:
		state = StateGrace
	case license.Expired:
		state = StateExpired
	}
	features := license.Payload.Features
	if len(features) == 0 {
		features = DefaultFeatures(license.Payload.Tier)
	}
	features = append([]Feature{}, features...)
	sort.Slice(features, func(i, j int) bool { return features[i] < features[j] })
	status := Status{
		Tier:             license.Payload.Tier,
		Subject:          license.Payload.Subject,
		LicenseID:        license.Payload.LicenseID,
		IssuedAt:         license.Payload.IssuedAt,
		ExpiresAt:        license.Payload.ExpiresAt,
		GraceEndsAt:      license.GraceEndsAt,
		OfflineGraceDays: license.Payload.OfflineGraceDays,
		MaxWorkspaces:    license.Payload.MaxWorkspaces,
		Valid:            license.Valid && loadErr == nil,
		State:            state,
		Enforcement:      mode,
		ReadOnly:         mode == ModeEnforce && (state == StateExpired || state == StateInvalid),
		Features:         features,
		Configured:       configured,
	}
	if loadErr != nil {
		status.Error = "configured license is missing, malformed, or has an invalid signature"
	}
	return status
}

func containsFeature(features []Feature, wanted Feature) bool {
	for _, feature := range features {
		if feature == wanted {
			return true
		}
	}
	return false
}

// Authorize decides whether a request may use feature. DELETE is always
// retained as a cleanup escape hatch. Authentic expired licenses may also
// read/export capabilities they previously owned; paid mutations stop after
// grace. Warn mode never blocks.
func (e *Enforcer) Authorize(feature Feature, method string) Decision {
	status := e.Status()
	decision := Decision{Allowed: true, Feature: feature, Status: status}
	if feature == "" || status.Enforcement == ModeOff {
		return decision
	}
	entitled := containsFeature(status.Features, feature)
	active := status.State == StateActive || status.State == StateGrace
	recoveryRead := status.State == StateExpired && entitled &&
		(method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions)
	cleanup := method == http.MethodDelete
	allowed := entitled && active || recoveryRead || cleanup
	if allowed {
		if status.State == StateGrace {
			decision.Warn = true
			decision.Code = "license_grace"
			decision.Message = "license is in its signed offline grace period"
		} else if status.State == StateExpired {
			decision.Warn = true
			decision.Code = "license_read_only"
			decision.Message = "commercial license is outside its usable period; paid mutations are read-only"
		} else if !entitled && cleanup {
			decision.Warn = true
			decision.Code = "license_cleanup_only"
			decision.Message = "cleanup remains available without a commercial entitlement"
		}
		return decision
	}
	decision.Code = "license_required"
	decision.Message = fmt.Sprintf("feature %s is not available for tier %s in license state %s", feature, status.Tier, status.State)
	if status.State == StateExpired || status.State == StateInvalid {
		decision.Code = "license_read_only"
		decision.Message = "commercial license is outside its usable period; reads, exports, and cleanup remain available"
	}
	if status.Enforcement == ModeWarn {
		decision.Allowed = true
		decision.Warn = true
		return decision
	}
	decision.Allowed = false
	return decision
}

// AuthorizeWorkspaceCreate applies both the Team feature gate and the signed
// named-workspace cap. currentNamed excludes the built-in default workspace.
func (e *Enforcer) AuthorizeWorkspaceCreate(currentNamed int) Decision {
	decision := e.Authorize(FeatureWorkspaces, http.MethodPost)
	if !decision.Allowed || decision.Status.Enforcement == ModeOff || decision.Status.MaxWorkspaces == 0 || currentNamed < decision.Status.MaxWorkspaces {
		return decision
	}
	decision.Code = "license_workspace_limit"
	decision.Message = fmt.Sprintf("license permits %d named workspaces; delete one or install an updated license", decision.Status.MaxWorkspaces)
	if decision.Status.Enforcement == ModeWarn {
		decision.Allowed, decision.Warn = true, true
		return decision
	}
	decision.Allowed = false
	return decision
}

// RequiredFeature maps a stripped admin path (for example /governance/rules)
// to its commercial entitlement. Unlisted/core/provider paths are Community.
func RequiredFeature(path string) Feature {
	path = "/" + strings.TrimPrefix(strings.TrimSpace(path), "/")
	path = strings.TrimPrefix(path, "/api/v1")
	switch {
	case path == "/workspaces" || strings.HasPrefix(path, "/workspaces/"):
		return FeatureWorkspaces
	case path == "/pods" || strings.HasPrefix(path, "/pods/"):
		return FeaturePods
	case path == "/chaos" || strings.HasPrefix(path, "/chaos/"):
		return FeatureChaos
	case path == "/sessions" || strings.HasPrefix(path, "/sessions/"):
		return FeatureSessions
	case path == "/analytics" || strings.HasPrefix(path, "/analytics/"):
		return FeatureObservability
	case path == "/events" || strings.HasPrefix(path, "/events/"),
		path == "/webhooks" || strings.HasPrefix(path, "/webhooks/"),
		path == "/webhook-deliveries" || strings.HasPrefix(path, "/webhook-deliveries/"):
		return FeatureEvents
	case path == "/mocks" || strings.HasPrefix(path, "/mocks/"),
		path == "/mock" || strings.HasPrefix(path, "/mock/"):
		return FeatureMocks
	case path == "/identity" || strings.HasPrefix(path, "/identity/"),
		path == "/scim" || strings.HasPrefix(path, "/scim/"),
		path == "/auth/saml" || strings.HasPrefix(path, "/auth/saml/"):
		return FeatureIdentity
	case path == "/governance" || strings.HasPrefix(path, "/governance/"):
		return FeatureGovernance
	case path == "/fidelity" || strings.HasPrefix(path, "/fidelity/"):
		return FeatureFidelity
	default:
		return ""
	}
}
