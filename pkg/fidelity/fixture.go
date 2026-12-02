package fidelity

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const fixtureFormat = "nimbus-conformance-fixture-v1"

var fixtureNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

const fixtureColumns = `id,workspace,name,run_id,capture_id,format,interaction_count,reviewed_by,document,created_at`

func validateFixtureInput(input *FixtureInput) error {
	input.Name = trim(input.Name, 63)
	if !input.Reviewed {
		return fmt.Errorf("reviewed must be true before replay evidence can be promoted")
	}
	if !fixtureNamePattern.MatchString(input.Name) {
		return fmt.Errorf("name must match %s", fixtureNamePattern.String())
	}
	return nil
}

func fixtureDocument(capture Capture, run ReplayRun, interactions []Interaction) (json.RawMessage, error) {
	fixture := ConformanceFixture{
		Format: fixtureFormat,
		Source: FixtureSource{CaptureID: capture.ID, ReplayID: run.ID, CaptureName: capture.Name},
		Capture: FixtureCapture{
			Name: capture.Name, Description: capture.Description, Source: capture.Source,
			Provider: capture.Provider, Service: capture.Service, Method: capture.Method,
			PathPattern: capture.PathPattern, IgnoreJSONPaths: capture.IgnoreJSONPaths,
			UnorderedJSONPaths: capture.UnorderedJSONPaths,
		},
		Interactions: make([]FixtureInteraction, 0, len(interactions)),
	}
	for _, interaction := range interactions {
		fixture.Interactions = append(fixture.Interactions, FixtureInteraction{
			Sequence: interaction.Sequence, Source: interaction.Source, Provider: interaction.Provider,
			Service: interaction.Service, Method: interaction.Method, Path: interaction.Path, Query: interaction.Query,
			RequestHeaders: interaction.RequestHeaders, Request: interaction.Request,
			ResponseStatus: interaction.ResponseStatus, ResponseHeaders: interaction.ResponseHeaders,
			Response: interaction.Response,
		})
	}
	document, err := json.Marshal(fixture)
	return json.RawMessage(document), err
}

func scanFixture(scanner interface{ Scan(...any) error }) (Fixture, error) {
	var fixture Fixture
	var document string
	err := scanner.Scan(&fixture.ID, &fixture.Workspace, &fixture.Name, &fixture.RunID, &fixture.CaptureID,
		&fixture.Format, &fixture.InteractionCount, &fixture.ReviewedBy, &document, &fixture.CreatedAt)
	if err == nil {
		fixture.Document = json.RawMessage(document)
	}
	return fixture, err
}

func (e *Engine) PromoteReplay(ctx context.Context, runID string, input FixtureInput) (Fixture, error) {
	if err := validateFixtureInput(&input); err != nil {
		return Fixture{}, err
	}
	run, err := e.GetReplayRun(ctx, runID)
	if err != nil {
		return Fixture{}, err
	}
	if run.Status != "completed" || run.Total < 1 || run.Matched != run.Total || run.Mismatched != 0 || run.Skipped != 0 || run.Errors != 0 || run.Error != "" {
		return Fixture{}, fmt.Errorf("only a completed replay with every interaction matched can be promoted")
	}
	capture, err := e.GetCapture(ctx, run.CaptureID)
	if err != nil {
		return Fixture{}, err
	}
	interactions, err := e.ListInteractions(ctx, capture.ID)
	if err != nil {
		return Fixture{}, err
	}
	if len(interactions) != run.Total {
		return Fixture{}, fmt.Errorf("replay evidence is incomplete: expected %d interactions, found %d", run.Total, len(interactions))
	}
	document, err := fixtureDocument(capture, run, interactions)
	if err != nil {
		return Fixture{}, err
	}
	fixture := Fixture{
		ID: fidelityID("fixture_"), Workspace: workspacectx.From(ctx), Name: input.Name,
		RunID: run.ID, CaptureID: capture.ID, Format: fixtureFormat, InteractionCount: len(interactions),
		ReviewedBy: actor(ctx), Document: document, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	_, err = e.store.DB().ExecContext(ctx, e.store.Rebind(`INSERT INTO fidelity_fixtures
		(workspace,id,name,run_id,capture_id,format,interaction_count,reviewed_by,document,created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)`), fixture.Workspace, fixture.ID, fixture.Name, fixture.RunID,
		fixture.CaptureID, fixture.Format, fixture.InteractionCount, fixture.ReviewedBy, string(fixture.Document), fixture.CreatedAt)
	if err != nil {
		return Fixture{}, fmt.Errorf("promote replay: %w", err)
	}
	return fixture, nil
}

func (e *Engine) GetFixture(ctx context.Context, id string) (Fixture, error) {
	return scanFixture(e.store.DB().QueryRowContext(ctx, e.store.Rebind(`SELECT `+fixtureColumns+`
		FROM fidelity_fixtures WHERE workspace=? AND id=?`), workspacectx.From(ctx), id))
}

func (e *Engine) ListFixtures(ctx context.Context, limit int) ([]Fixture, error) {
	if limit < 1 || limit > 500 {
		limit = 100
	}
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT `+fixtureColumns+`
		FROM fidelity_fixtures WHERE workspace=? ORDER BY created_at DESC,id LIMIT ?`), workspacectx.From(ctx), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	fixtures := []Fixture{}
	for rows.Next() {
		fixture, err := scanFixture(rows)
		if err != nil {
			return nil, err
		}
		fixtures = append(fixtures, fixture)
	}
	return fixtures, rows.Err()
}

func (e *Engine) DeleteFixture(ctx context.Context, id string) (bool, error) {
	result, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`DELETE FROM fidelity_fixtures WHERE workspace=? AND id=?`),
		workspacectx.From(ctx), id)
	if err != nil {
		return false, err
	}
	deleted, err := result.RowsAffected()
	return deleted > 0, err
}
