package marketplace

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/featuregate"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

type comparisonValidator struct {
	calls     []string
	variables []map[string]any
	statuses  map[string]string
	plans     map[string]PlanSummary
}

func (v *comparisonValidator) Engines(context.Context) EngineCatalog { return EngineCatalog{} }

func (v *comparisonValidator) Validate(_ context.Context, detail ModuleDetail, variables map[string]any, engine string) ValidationReport {
	v.calls = append(v.calls, engine)
	copied := make(map[string]any, len(variables))
	for name, value := range variables {
		copied[name] = value
	}
	v.variables = append(v.variables, copied)
	status := v.statuses[engine]
	if status == "" {
		status = "passed"
	}
	plan := v.plans[engine]
	if plan.Resources == 0 {
		plan = PlanSummary{Resources: 1, Add: 1}
	}
	return ValidationReport{
		ID: "mkt_" + engine, Status: status, Module: detail.ModuleSummary,
		ExecutionEngine: engine, ExecutionEngineVersion: map[string]string{EngineOpenTofu: "1.12.6", EngineTerraform: "1.16.3"}[engine],
		StartedAt: "2026-12-23T00:00:00Z", FinishedAt: "2026-12-23T00:00:01Z",
		DurationMS:     map[string]int64{EngineOpenTofu: 1, EngineTerraform: 999}[engine],
		ProvidedInputs: len(variables), Plan: plan,
		Compatibility: Compatibility{Basis: engine + " plan", Total: 1, Supported: 1, Percentage: 100, Resources: []AnalyzedResource{{
			Address: "aws_s3_bucket.example", Type: "aws_s3_bucket", Name: "example", Status: ResourceSupported,
			Reason: "supported", Monthly: map[string]float64{EngineOpenTofu: 1, EngineTerraform: 2}[engine],
		}}},
		Stages: []StageResult{{Name: "plan", Status: status, DurationMS: 5}},
		Logs:   []ValidationLog{{At: "2026-12-23T00:00:00Z", Level: "info", Stage: engine, Message: engine}},
	}
}

func comparisonTestService(validator Validator) *Service {
	return &Service{
		registry: fakeRegistry{detail: ModuleDetail{
			ModuleSummary: ModuleSummary{Address: "aws-ia/vpc/aws", Namespace: "aws-ia", Name: "vpc", System: "aws", Version: "4.9.0", Official: true, Verified: true},
			Inputs:        []ModuleInput{{Name: "name", Type: "string", Required: true}},
		}},
		validator: validator,
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		features:  featuregate.Static(map[featuregate.Key]bool{featuregate.MarketplaceComparisons: true}),
	}
}

func comparisonRequest(ctx context.Context, body string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/marketplace/validations/comparisons", strings.NewReader(body))
	return request.WithContext(ctx)
}

func decodeComparisonResponse(t *testing.T, recorder *httptest.ResponseRecorder) ComparisonReport {
	t.Helper()
	var response struct {
		Comparison ComparisonReport `json:"comparison"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response.Comparison
}

func TestHTTPComparisonRunsBothEnginesSequentiallyWithIdenticalInputs(t *testing.T) {
	validator := &comparisonValidator{}
	service := comparisonTestService(validator)
	mux := http.NewServeMux()
	RegisterRoutes(mux, service)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, comparisonRequest(context.Background(), `{"namespace":"aws-ia","name":"vpc","provider":"aws","version":"4.9.0","variables":{"name":"secret-value"}}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("comparison response = %d %s", recorder.Code, recorder.Body)
	}
	report := decodeComparisonResponse(t, recorder)
	if !reflect.DeepEqual(validator.calls, []string{EngineOpenTofu, EngineTerraform}) || !reflect.DeepEqual(validator.variables[0], validator.variables[1]) {
		t.Fatalf("engines = %v, variables = %#v", validator.calls, validator.variables)
	}
	if report.Status != "matched" || report.Differences != (ComparisonDifferences{}) || !strings.HasPrefix(report.ID, "cmp_") {
		t.Fatalf("matched report = %+v", report)
	}
	if report.Results.OpenTofu.ExecutionEngine != EngineOpenTofu || report.Results.OpenTofu.ExecutionEngineVersion != "1.12.6" ||
		report.Results.Terraform.ExecutionEngine != EngineTerraform || report.Results.Terraform.ExecutionEngineVersion != "1.16.3" {
		t.Fatalf("engine evidence = %+v", report.Results)
	}
}

func TestHTTPComparisonReportsDifferencesAndRunsBothAfterFailure(t *testing.T) {
	for _, test := range []struct {
		name        string
		statuses    map[string]string
		plans       map[string]PlanSummary
		want        string
		differences ComparisonDifferences
	}{
		{name: "different plan", plans: map[string]PlanSummary{EngineTerraform: {Resources: 2, Add: 2}}, want: "different", differences: ComparisonDifferences{Plan: true}},
		{name: "failed engine", statuses: map[string]string{EngineOpenTofu: "failed"}, want: "failed", differences: ComparisonDifferences{Status: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			validator := &comparisonValidator{statuses: test.statuses, plans: test.plans}
			mux := http.NewServeMux()
			RegisterRoutes(mux, comparisonTestService(validator))
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, comparisonRequest(context.Background(), `{"namespace":"aws-ia","name":"vpc","provider":"aws","variables":{"name":"demo"}}`))
			report := decodeComparisonResponse(t, recorder)
			if recorder.Code != http.StatusOK || report.Status != test.want || report.Differences != test.differences || len(validator.calls) != 2 {
				t.Fatalf("response = %d %+v calls=%v", recorder.Code, report, validator.calls)
			}
		})
	}
}

func TestHTTPComparisonDisabledUsesStructuredEnvelopeForBothRoutes(t *testing.T) {
	validator := &comparisonValidator{}
	service := comparisonTestService(validator)
	service.features = featuregate.Defaults()
	mux := http.NewServeMux()
	RegisterRoutes(mux, service)
	for _, request := range []*http.Request{
		comparisonRequest(context.Background(), `{}`),
		httptest.NewRequest(http.MethodGet, "/api/v1/marketplace/validations/comparisons/cmp_test", nil),
	} {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, request)
		var response struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
				Details any    `json:"details"`
			} `json:"error"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if recorder.Code != http.StatusForbidden || response.Error.Code != "feature_disabled" || response.Error.Message == "" || response.Error.Details != nil || len(validator.calls) != 0 {
			t.Fatalf("disabled response = %d %s", recorder.Code, recorder.Body)
		}
	}
}

func TestHTTPComparisonUsesExistingRequestValidation(t *testing.T) {
	validator := &comparisonValidator{}
	mux := http.NewServeMux()
	RegisterRoutes(mux, comparisonTestService(validator))
	for _, body := range []string{
		`{"namespace":"aws-ia","name":"vpc","provider":"aws","variables":{}}`,
		`{"namespace":"aws-ia","name":"vpc","provider":"aws","variables":{"name":3}}`,
		`{"namespace":"aws-ia","name":"vpc","provider":"aws","variables":{"name":"demo","unknown":true}}`,
		`{"namespace":"aws-ia","name":"vpc","provider":"aws","variables":{"name":"demo"},"engine":"terraform"}`,
	} {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, comparisonRequest(context.Background(), body))
		if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"error":{"code":`) {
			t.Fatalf("invalid request response = %d %s", recorder.Code, recorder.Body)
		}
	}
	if len(validator.calls) != 0 {
		t.Fatalf("invalid requests executed engines: %v", validator.calls)
	}
}

func TestComparisonPersistenceIsWorkspaceScopedAndRedacted(t *testing.T) {
	store, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.ApplyMigrations(append(workspaces.Migrations(), Migrations()...)); err != nil {
		t.Fatal(err)
	}
	for _, workspace := range []string{"team-a", "team-b"} {
		if _, err := store.DB().Exec(`INSERT INTO workspaces(name,display_name,description,owner,created_at,updated_at) VALUES (?,?,'','','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`, workspace, workspace); err != nil {
			t.Fatal(err)
		}
	}
	validator := &comparisonValidator{}
	service := comparisonTestService(validator)
	service.store = store
	service.historyRetention = 90 * 24 * 60 * 60 * 1e9
	mux := http.NewServeMux()
	RegisterRoutes(mux, service)
	teamA := workspacectx.With(context.Background(), "team-a")
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, comparisonRequest(teamA, `{"namespace":"aws-ia","name":"vpc","provider":"aws","variables":{"name":"do-not-persist-this-secret"}}`))
	if recorder.Code != http.StatusOK {
		t.Fatalf("persist comparison = %d %s", recorder.Code, recorder.Body)
	}
	report := decodeComparisonResponse(t, recorder)
	var raw string
	if err := store.DB().QueryRow(`SELECT report_json FROM marketplace_comparisons WHERE workspace='team-a' AND id=?`, report.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "do-not-persist-this-secret") || strings.Contains(raw, "variables") || strings.Contains(raw, "planned_values") {
		t.Fatalf("comparison persisted private input or plan attributes: %s", raw)
	}
	get := httptest.NewRequest(http.MethodGet, "/api/v1/marketplace/validations/comparisons/"+report.ID, nil).WithContext(teamA)
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, get)
	if recorder.Code != http.StatusOK || decodeComparisonResponse(t, recorder).ID != report.ID {
		t.Fatalf("get comparison = %d %s", recorder.Code, recorder.Body)
	}
	teamB := workspacectx.With(context.Background(), "team-b")
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, get.WithContext(teamB))
	if recorder.Code != http.StatusNotFound || !strings.Contains(recorder.Body.String(), "comparison_not_found") {
		t.Fatalf("cross-workspace get = %d %s", recorder.Code, recorder.Body)
	}
}
