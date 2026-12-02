package chaos

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/cluster"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const (
	maxScenarioSteps = 100
	maxScenarioCalls = 1_000_000
	maxScenarioDelay = 60_000
)

var (
	ErrScenarioNotFound = errors.New("chaos scenario not found")
	ErrScenarioConflict = errors.New("chaos scenario name already exists")
	ErrScenarioInvalid  = errors.New("invalid chaos scenario")
)

// ScenarioStep is one deterministic response phase. Status zero passes the
// request through to the emulator. A non-zero status short-circuits it. Calls
// is the exact number of matching calls for which the phase is active.
type ScenarioStep struct {
	Name      string            `json:"name"`
	Calls     int               `json:"calls"`
	LatencyMS int               `json:"latency_ms,omitempty"`
	Status    int               `json:"status,omitempty"`
	Body      string            `json:"body,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
}

type ScenarioState struct {
	Step       int    `json:"step"`
	StepCall   int    `json:"step_call"`
	TotalCalls int64  `json:"total_calls"`
	Completed  bool   `json:"completed"`
	Transition string `json:"transition,omitempty"`
}

// Scenario is a workspace-scoped, ordered provider-call script. The same
// matcher and specificity rules used by probabilistic chaos rules apply.
type Scenario struct {
	ID          int64          `json:"id"`
	Workspace   string         `json:"workspace,omitempty"`
	Name        string         `json:"name"`
	Namespace   string         `json:"namespace,omitempty"`
	Provider    string         `json:"provider,omitempty"`
	Service     string         `json:"service,omitempty"`
	PathPattern string         `json:"path_pattern,omitempty"`
	Enabled     bool           `json:"enabled"`
	Repeat      bool           `json:"repeat"`
	Steps       []ScenarioStep `json:"steps"`
	State       ScenarioState  `json:"state"`
	CreatedAt   string         `json:"created_at"`
	UpdatedAt   string         `json:"updated_at"`
}

type scenarioScanner interface {
	Scan(...any) error
}

func scanScenario(row scenarioScanner) (Scenario, error) {
	var scenario Scenario
	var enabled, repeat, completed int
	var stepsJSON string
	err := row.Scan(&scenario.ID, &scenario.Workspace, &scenario.Name,
		&scenario.Namespace, &scenario.Provider, &scenario.Service,
		&scenario.PathPattern, &enabled, &repeat, &stepsJSON,
		&scenario.State.Step, &scenario.State.StepCall, &scenario.State.TotalCalls,
		&completed, &scenario.CreatedAt, &scenario.UpdatedAt)
	if err != nil {
		return Scenario{}, err
	}
	if err := json.Unmarshal([]byte(stepsJSON), &scenario.Steps); err != nil {
		return Scenario{}, fmt.Errorf("chaos: decode scenario %d steps: %w", scenario.ID, err)
	}
	scenario.Enabled = enabled != 0
	scenario.Repeat = repeat != 0
	scenario.State.Completed = completed != 0
	if !scenario.State.Completed && scenario.State.Step >= 0 && scenario.State.Step < len(scenario.Steps) {
		scenario.State.Transition = scenario.Steps[scenario.State.Step].Name
	}
	return scenario, nil
}

const scenarioColumns = `id,workspace,name,namespace,provider,service,path_pattern,
	enabled,repeat_scenario,steps_json,cursor_step,cursor_call,total_calls,completed,
	created_at,updated_at`

func normalizeScenario(scenario Scenario) Scenario {
	scenario.Name = strings.TrimSpace(scenario.Name)
	scenario.Namespace = strings.TrimSpace(scenario.Namespace)
	scenario.Provider = strings.ToLower(strings.TrimSpace(scenario.Provider))
	scenario.Service = strings.ToLower(strings.TrimSpace(scenario.Service))
	scenario.PathPattern = strings.TrimSpace(scenario.PathPattern)
	for index := range scenario.Steps {
		scenario.Steps[index].Name = strings.TrimSpace(scenario.Steps[index].Name)
	}
	return scenario
}

func invalidScenario(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrScenarioInvalid, fmt.Sprintf(format, args...))
}

func validateScenario(scenario Scenario) error {
	if scenario.Name == "" || len(scenario.Name) > 120 {
		return invalidScenario("name is required and must be at most 120 characters")
	}
	for label, value := range map[string]string{
		"name": scenario.Name, "namespace": scenario.Namespace, "service": scenario.Service,
	} {
		if len(value) > 128 || strings.ContainsAny(value, "\x00\r\n") {
			return invalidScenario("%s is invalid or exceeds 128 characters", label)
		}
	}
	switch scenario.Provider {
	case "", "aws", "azure", "gcp":
	default:
		return invalidScenario("provider must be empty, aws, azure, or gcp")
	}
	if len(scenario.PathPattern) > 2048 || strings.ContainsAny(scenario.PathPattern, "\x00\r\n") {
		return invalidScenario("path_pattern is invalid or exceeds 2048 characters")
	}
	if scenario.PathPattern != "" && !strings.HasPrefix(scenario.PathPattern, "/") {
		return invalidScenario("path_pattern must begin with /")
	}
	if strings.Count(scenario.PathPattern, "*") > 1 ||
		(strings.Contains(scenario.PathPattern, "*") && !strings.HasSuffix(scenario.PathPattern, "*")) {
		return invalidScenario("path_pattern may contain one wildcard only at the end")
	}
	if len(scenario.Steps) == 0 || len(scenario.Steps) > maxScenarioSteps {
		return invalidScenario("steps must contain between 1 and %d entries", maxScenarioSteps)
	}
	for index, step := range scenario.Steps {
		if step.Name == "" || len(step.Name) > 120 || strings.ContainsAny(step.Name, "\x00\r\n") {
			return invalidScenario("steps[%d].name is required and must be at most 120 characters", index)
		}
		if step.Calls < 1 || step.Calls > maxScenarioCalls {
			return invalidScenario("steps[%d].calls must be between 1 and %d", index, maxScenarioCalls)
		}
		if step.LatencyMS < 0 || step.LatencyMS > maxScenarioDelay {
			return invalidScenario("steps[%d].latency_ms must be between 0 and %d", index, maxScenarioDelay)
		}
		if step.Status != 0 && (step.Status < 400 || step.Status > 599) {
			return invalidScenario("steps[%d].status must be zero or an HTTP error status code", index)
		}
		if len(step.Body) > maxBodyBytes {
			return invalidScenario("steps[%d].body exceeds %d bytes", index, maxBodyBytes)
		}
		for name, value := range step.Headers {
			canonical := http.CanonicalHeaderKey(name)
			if name != strings.TrimSpace(name) || !validScenarioHeaderName(name) ||
				!validScenarioHeaderValue(value) || forbiddenScenarioHeader(canonical) {
				return invalidScenario("steps[%d].headers contains an invalid header", index)
			}
		}
	}
	return nil
}

func (e *Engine) ListScenariosContext(ctx context.Context) ([]Scenario, error) {
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT `+scenarioColumns+`
		FROM chaos_scenarios WHERE workspace = ? ORDER BY id`), workspacectx.From(ctx))
	if err != nil {
		return nil, fmt.Errorf("chaos: list scenarios: %w", err)
	}
	defer rows.Close()
	scenarios := []Scenario{}
	for rows.Next() {
		scenario, scanErr := scanScenario(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		scenarios = append(scenarios, scenario)
	}
	return scenarios, rows.Err()
}

func (e *Engine) GetScenarioContext(ctx context.Context, id int64) (Scenario, error) {
	scenario, err := scanScenario(e.store.DB().QueryRowContext(ctx, e.store.Rebind(`SELECT `+scenarioColumns+`
		FROM chaos_scenarios WHERE workspace = ? AND id = ?`), workspacectx.From(ctx), id))
	if errors.Is(err, sql.ErrNoRows) {
		return Scenario{}, ErrScenarioNotFound
	}
	if err != nil {
		return Scenario{}, fmt.Errorf("chaos: get scenario: %w", err)
	}
	return scenario, nil
}

func (e *Engine) CreateScenarioContext(ctx context.Context, scenario Scenario) (Scenario, error) {
	scenario = normalizeScenario(scenario)
	if err := validateScenario(scenario); err != nil {
		return Scenario{}, err
	}
	steps, err := json.Marshal(scenario.Steps)
	if err != nil {
		return Scenario{}, fmt.Errorf("chaos: encode scenario steps: %w", err)
	}
	scenario.Workspace = workspacectx.From(ctx)
	scenario.Enabled = true
	scenario.State = ScenarioState{Transition: scenario.Steps[0].Name}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	scenario.CreatedAt, scenario.UpdatedAt = now, now
	query := `INSERT INTO chaos_scenarios
		(workspace,name,namespace,provider,service,path_pattern,enabled,repeat_scenario,
		 steps_json,cursor_step,cursor_call,total_calls,completed,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,0,0,0,0,?,?)`
	args := []any{scenario.Workspace, scenario.Name, scenario.Namespace, scenario.Provider,
		scenario.Service, scenario.PathPattern, 1, boolInt(scenario.Repeat), string(steps), now, now}
	if e.store.Dialect() == db.DialectPostgres {
		err = e.store.DB().QueryRowContext(ctx, e.store.Rebind(query+` RETURNING id`), args...).Scan(&scenario.ID)
	} else {
		var result sql.Result
		result, err = e.store.DB().ExecContext(ctx, e.store.Rebind(query), args...)
		if err == nil {
			scenario.ID, err = result.LastInsertId()
		}
	}
	if err != nil {
		if isUniqueConstraint(err) {
			return Scenario{}, ErrScenarioConflict
		}
		return Scenario{}, fmt.Errorf("chaos: create scenario: %w", err)
	}
	e.invalidateScenarioCache()
	e.notify(ctx, cluster.TopicChaosScenarios, map[string]any{"operation": "create", "id": scenario.ID})
	return scenario, nil
}

func isUniqueConstraint(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "unique constraint") || strings.Contains(message, "duplicate key")
}

func forbiddenScenarioHeader(name string) bool {
	switch name {
	case "Connection", "Content-Length", "Keep-Alive", "Proxy-Authenticate",
		"Proxy-Authorization", "Set-Cookie", "Te", "Trailer", "Transfer-Encoding", "Upgrade":
		return true
	default:
		return false
	}
}

func validScenarioHeaderName(name string) bool {
	if name == "" || len(name) > 256 {
		return false
	}
	for index := 0; index < len(name); index++ {
		char := name[index]
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || strings.ContainsRune("!#$%&'*+-.^_`|~", rune(char)) {
			continue
		}
		return false
	}
	return true
}

func validScenarioHeaderValue(value string) bool {
	if len(value) > 8<<10 {
		return false
	}
	for index := 0; index < len(value); index++ {
		char := value[index]
		if (char < 0x20 && char != '\t') || char == 0x7f {
			return false
		}
	}
	return true
}

func (e *Engine) UpdateScenarioContext(ctx context.Context, id int64, scenario Scenario, reset bool) (Scenario, error) {
	scenario = normalizeScenario(scenario)
	if err := validateScenario(scenario); err != nil {
		return Scenario{}, err
	}
	steps, err := json.Marshal(scenario.Steps)
	if err != nil {
		return Scenario{}, fmt.Errorf("chaos: encode scenario steps: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	stateSQL := ""
	if reset {
		stateSQL = ",cursor_step=0,cursor_call=0,total_calls=0,completed=0"
	}
	result, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`UPDATE chaos_scenarios SET
		name=?,namespace=?,provider=?,service=?,path_pattern=?,enabled=?,repeat_scenario=?,
		steps_json=?,updated_at=?`+stateSQL+` WHERE workspace=? AND id=?`),
		scenario.Name, scenario.Namespace, scenario.Provider, scenario.Service,
		scenario.PathPattern, boolInt(scenario.Enabled), boolInt(scenario.Repeat), string(steps), now,
		workspacectx.From(ctx), id)
	if err != nil {
		if isUniqueConstraint(err) {
			return Scenario{}, ErrScenarioConflict
		}
		return Scenario{}, fmt.Errorf("chaos: update scenario: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return Scenario{}, ErrScenarioNotFound
	}
	e.invalidateScenarioCache()
	e.notify(ctx, cluster.TopicChaosScenarios, map[string]any{"operation": "update", "id": id})
	return e.GetScenarioContext(ctx, id)
}

func (e *Engine) DeleteScenarioContext(ctx context.Context, id int64) error {
	result, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`DELETE FROM chaos_scenarios
		WHERE workspace=? AND id=?`), workspacectx.From(ctx), id)
	if err != nil {
		return fmt.Errorf("chaos: delete scenario: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrScenarioNotFound
	}
	e.invalidateScenarioCache()
	e.notify(ctx, cluster.TopicChaosScenarios, map[string]any{"operation": "delete", "id": id})
	return nil
}

func (e *Engine) ResetScenarioContext(ctx context.Context, id int64) (Scenario, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`UPDATE chaos_scenarios SET
		cursor_step=0,cursor_call=0,total_calls=0,completed=0,updated_at=?
		WHERE workspace=? AND id=?`), now, workspacectx.From(ctx), id)
	if err != nil {
		return Scenario{}, fmt.Errorf("chaos: reset scenario: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return Scenario{}, ErrScenarioNotFound
	}
	e.invalidateScenarioCache()
	e.notify(ctx, cluster.TopicChaosScenarios, map[string]any{"operation": "reset", "id": id})
	return e.GetScenarioContext(ctx, id)
}

func (scenario Scenario) matches(req matchRequest) bool {
	return Rule{Workspace: scenario.Workspace, Namespace: scenario.Namespace,
		Provider: scenario.Provider, Service: scenario.Service,
		PathPattern: scenario.PathPattern}.matches(req)
}

func (scenario Scenario) specificity() int {
	return Rule{Namespace: scenario.Namespace, Provider: scenario.Provider,
		Service: scenario.Service, PathPattern: scenario.PathPattern}.specificity()
}

func (e *Engine) cachedScenarios() []Scenario {
	e.mu.Lock()
	defer e.mu.Unlock()
	if time.Since(e.scenariosLoaded) < time.Second {
		return e.scenarios
	}
	rows, err := e.store.DB().Query(`SELECT ` + scenarioColumns + ` FROM chaos_scenarios
		WHERE enabled=1 AND completed=0 ORDER BY id`)
	if err != nil {
		return e.scenarios
	}
	defer rows.Close()
	scenarios := []Scenario{}
	for rows.Next() {
		scenario, scanErr := scanScenario(rows)
		if scanErr != nil {
			return e.scenarios
		}
		scenarios = append(scenarios, scenario)
	}
	e.scenarios, e.scenariosLoaded = scenarios, time.Now()
	return e.scenarios
}

func (e *Engine) invalidateScenarioCache() {
	e.mu.Lock()
	e.scenariosLoaded = time.Time{}
	e.mu.Unlock()
}

func (e *Engine) matchScenario(req matchRequest) *Scenario {
	if req.Workspace == "" {
		req.Workspace = workspacectx.DefaultName
	}
	scenarios := e.cachedScenarios()
	var best *Scenario
	for index := range scenarios {
		scenario := &scenarios[index]
		if !scenario.matches(req) {
			continue
		}
		if best == nil || scenario.specificity() > best.specificity() ||
			(scenario.specificity() == best.specificity() &&
				(len(scenario.PathPattern) > len(best.PathPattern) ||
					(len(scenario.PathPattern) == len(best.PathPattern) && scenario.ID < best.ID))) {
			best = scenario
		}
	}
	if best == nil {
		return nil
	}
	copy := *best
	return &copy
}

type scenarioAction struct {
	ScenarioID int64
	Name       string
	Step       ScenarioStep
}

// consumeScenario atomically claims one call from the selected scenario. A
// process mutex protects SQLite; PostgreSQL additionally locks the row so
// multiple Nimbus replicas cannot consume the same transition.
func (e *Engine) consumeScenario(ctx context.Context, id int64) (*scenarioAction, error) {
	e.scenarioMu.Lock()
	defer e.scenarioMu.Unlock()
	tx, err := e.store.DB().BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	query := `SELECT ` + scenarioColumns + ` FROM chaos_scenarios WHERE workspace=? AND id=? AND enabled=1`
	if e.store.Dialect() == db.DialectPostgres {
		query += ` FOR UPDATE`
	}
	scenario, err := scanScenario(tx.QueryRowContext(ctx, e.store.Rebind(query), workspacectx.From(ctx), id))
	if errors.Is(err, sql.ErrNoRows) || scenario.State.Completed {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if scenario.State.Step < 0 || scenario.State.Step >= len(scenario.Steps) {
		return nil, fmt.Errorf("chaos: scenario %d has invalid cursor", id)
	}
	action := &scenarioAction{ScenarioID: scenario.ID, Name: scenario.Name, Step: scenario.Steps[scenario.State.Step]}
	nextStep := scenario.State.Step
	nextCall := scenario.State.StepCall + 1
	completed := 0
	if nextCall >= action.Step.Calls {
		nextStep++
		nextCall = 0
		if nextStep >= len(scenario.Steps) {
			if scenario.Repeat {
				nextStep = 0
			} else {
				nextStep = len(scenario.Steps)
				completed = 1
			}
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.ExecContext(ctx, e.store.Rebind(`UPDATE chaos_scenarios SET
		cursor_step=?,cursor_call=?,total_calls=total_calls+1,completed=?,updated_at=?
		WHERE workspace=? AND id=?`), nextStep, nextCall, completed, now,
		workspacectx.From(ctx), id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if completed != 0 {
		e.invalidateScenarioCache()
	}
	return action, nil
}

func writeScenarioResponse(w http.ResponseWriter, action *scenarioAction) {
	for name, value := range action.Step.Headers {
		w.Header().Set(http.CanonicalHeaderKey(name), value)
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/json")
	}
	w.Header().Set("X-Nimbus-Scenario", action.Name)
	w.Header().Set("X-Nimbus-Scenario-Step", action.Step.Name)
	if action.Step.Status == http.StatusTooManyRequests && w.Header().Get("Retry-After") == "" {
		w.Header().Set("Retry-After", "1")
	}
	w.WriteHeader(action.Step.Status)
	body := action.Step.Body
	if body == "" {
		body = fmt.Sprintf(`{"error":"scenario injected","scenario":%q,"step":%q}`, action.Name, action.Step.Name)
	}
	_, _ = w.Write([]byte(body))
}
