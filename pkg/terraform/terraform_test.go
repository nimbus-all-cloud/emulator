package terraform

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

// addendumADDL mirrors the primary-table contract (name, region,
// attributes, created_at, updated_at; azure key vault adds resource_group).
const addendumADDL = `
CREATE TABLE IF NOT EXISTS aws_s3_buckets (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT, updated_at TEXT, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS aws_sqs_queues (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', url TEXT NOT NULL DEFAULT '', created_at TEXT, updated_at TEXT, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS aws_sns_topics (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', arn TEXT NOT NULL DEFAULT '', created_at TEXT, updated_at TEXT, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS aws_dynamodb_tables (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT, updated_at TEXT, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS aws_lambda_functions (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT, updated_at TEXT, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS aws_secrets (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT, updated_at TEXT, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS aws_ecr_repositories (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT, updated_at TEXT, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS aws_eventbridge_rules (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT, updated_at TEXT, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS aws_kinesis_streams (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT, updated_at TEXT, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS aws_sfn_state_machines (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT, updated_at TEXT, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS azure_resource_groups (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL, updated_at TEXT NOT NULL, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS azure_blob_containers (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL, updated_at TEXT NOT NULL, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS azure_keyvaults (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, resource_group TEXT NOT NULL DEFAULT '', region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL, updated_at TEXT NOT NULL, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS gcp_gcs_buckets (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT, updated_at TEXT, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS gcp_pubsub_topics (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT, updated_at TEXT, PRIMARY KEY(workspace,name));
CREATE TABLE IF NOT EXISTS gcp_sql_instances (workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL, region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}', created_at TEXT, updated_at TEXT, PRIMARY KEY(workspace,name));
`

func newTestStore(t *testing.T) *db.Store {
	t.Helper()
	st, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.ApplyMigrations(nil); err != nil { // core tables incl. resources
		t.Fatalf("apply core migrations: %v", err)
	}
	if _, err := st.DB().Exec(addendumADDL); err != nil {
		t.Fatalf("create service tables: %v", err)
	}
	return st
}

func loadFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/sample.tfstate")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

func countRows(t *testing.T, st *db.Store, table string) int {
	t.Helper()
	var n int
	if err := st.DB().QueryRow(`SELECT COUNT(1) FROM ` + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestParseStateV4(t *testing.T) {
	st, err := ParseState(loadFixture(t))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if st.Version != 4 || st.Serial != 12 {
		t.Fatalf("unexpected header: version=%d serial=%d", st.Version, st.Serial)
	}
	if len(st.Resources) != 6 {
		t.Fatalf("expected 6 resources, got %d", len(st.Resources))
	}
}

func TestParseLegacyModules(t *testing.T) {
	legacy := []byte(`{
		"version": 3,
		"serial": 1,
		"modules": [
			{
				"path": ["root"],
				"resources": {
					"aws_sqs_queue.legacy_q": {
						"type": "aws_sqs_queue",
						"primary": {"attributes": {"name": "legacy-q", "region": "us-west-2"}}
					},
					"aws_s3_bucket.old[0]": {
						"type": "aws_s3_bucket",
						"primary": {"attributes": {"bucket": "old-bucket"}}
					}
				}
			}
		]
	}`)
	st, err := ParseState(legacy)
	if err != nil {
		t.Fatalf("parse legacy: %v", err)
	}
	if len(st.Resources) != 2 {
		t.Fatalf("expected 2 normalized resources, got %d", len(st.Resources))
	}
	store := newTestStore(t)
	res, err := Import(store, st)
	if err != nil {
		t.Fatalf("import legacy: %v", err)
	}
	if res.Imported != 2 || len(res.Skipped) != 0 {
		t.Fatalf("legacy import = %+v", res)
	}
	if countRows(t, store, "aws_sqs_queues") != 1 || countRows(t, store, "aws_s3_buckets") != 1 {
		t.Fatal("legacy rows not hydrated into primary tables")
	}
}

func TestValidateStateClassifiesSupportedUnsupportedAndIgnoredResources(t *testing.T) {
	state := &State{Version: 4, Resources: []StateResource{
		{
			Module: "module.storage", Mode: "managed", Type: "aws_s3_bucket", Name: "assets",
			Provider:  `provider["registry.terraform.io/hashicorp/aws"]`,
			Instances: []StateInstance{{Attributes: map[string]any{"bucket": "assets"}}},
		},
		{
			Mode: "managed", Type: "github_repository", Name: "nimbus",
			Provider:  `provider["registry.terraform.io/integrations/github"]`,
			Instances: []StateInstance{{Attributes: map[string]any{"name": "nimbus"}}},
		},
		{
			Mode: "data", Type: "aws_caller_identity", Name: "current",
			Provider:  `provider["registry.terraform.io/hashicorp/aws"]`,
			Instances: []StateInstance{{Attributes: map[string]any{"account_id": "123456789012"}}},
		},
	}}

	result := ValidateState(state)
	if !result.Valid || !result.CanImport || result.Total != 3 || result.Supported != 1 || result.Unsupported != 1 || result.Ignored != 1 || result.ImportableInstances != 1 {
		t.Fatalf("validation summary = %+v", result)
	}
	if got := result.Resources[0]; got.Address != "module.storage.aws_s3_bucket.assets" || !got.Supported || got.Status != "supported" || got.Target == nil || got.Target.Service != "s3" {
		t.Fatalf("supported resource = %+v", got)
	}
	if got := result.Resources[1]; got.Provider != "github" || got.Supported || got.Status != "unsupported" || !strings.Contains(got.Reason, "No Nimbus Terraform mapping") {
		t.Fatalf("unsupported resource = %+v", got)
	}
	if got := result.Resources[2]; got.Status != "ignored" || got.Supported || !strings.Contains(got.Reason, "not imported") {
		t.Fatalf("ignored resource = %+v", got)
	}
}

func TestImportHydratesResourcesAndPrimaryTables(t *testing.T) {
	store := newTestStore(t)
	state, err := ParseState(loadFixture(t))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	res, err := Import(store, state)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.Imported != 4 {
		t.Fatalf("imported = %d, want 4 (%+v)", res.Imported, res.Resources)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Type != "aws_ec2_instance" || res.Skipped[0].Name != "unsupported_box" {
		t.Fatalf("skipped = %+v", res.Skipped)
	}

	// Generic registry rows.
	want := []ImportedResource{
		{Provider: "aws", Service: "s3", Type: "bucket", Name: "nimbus-assets"},
		{Provider: "aws", Service: "sqs", Type: "queue", Name: "jobs-queue"},
		{Provider: "azure", Service: "resourcegroups", Type: "resource_group", Name: "core-rg"},
		{Provider: "gcp", Service: "storage", Type: "bucket", Name: "nimbus-backups"},
	}
	for _, w := range want {
		row, err := store.GetResource(db.ResourceID(w.Provider, w.Service, w.Type, w.Name))
		if err != nil || row == nil {
			t.Fatalf("registry row missing for %+v (err=%v)", w, err)
		}
		var attrs map[string]any
		if err := json.Unmarshal([]byte(row.Attributes), &attrs); err != nil {
			t.Fatalf("attributes not JSON for %s: %v", row.ID, err)
		}
	}

	// Minimal service-table rows.
	for table, want1 := range map[string]int{
		"aws_s3_buckets": 1, "aws_sqs_queues": 1,
		"azure_resource_groups": 1, "gcp_gcs_buckets": 1,
	} {
		if n := countRows(t, store, table); n != want1 {
			t.Fatalf("%s rows = %d, want %d", table, n, want1)
		}
	}
	// Data sources are not imported.
	if n := countRows(t, store, "aws_s3_buckets"); n != 1 {
		t.Fatalf("data source leaked into import: %d s3 rows", n)
	}
	// Region columns populated.
	var region string
	if err := store.DB().QueryRow(`SELECT region FROM azure_resource_groups WHERE name='core-rg'`).Scan(&region); err != nil || region != "westeurope" {
		t.Fatalf("azure region = %q err=%v", region, err)
	}
	if err := store.DB().QueryRow(`SELECT region FROM gcp_gcs_buckets WHERE name='nimbus-backups'`).Scan(&region); err != nil || region != "EU" {
		t.Fatalf("gcp region = %q err=%v", region, err)
	}
}

func TestImportIdempotent(t *testing.T) {
	store := newTestStore(t)
	raw := loadFixture(t)
	for i := 0; i < 2; i++ {
		state, err := ParseState(raw)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if _, err := Import(store, state); err != nil {
			t.Fatalf("import %d: %v", i, err)
		}
	}
	if n := countRows(t, store, "resources"); n != 4 {
		t.Fatalf("resources rows after re-import = %d, want 4", n)
	}
	if n := countRows(t, store, "aws_sqs_queues"); n != 1 {
		t.Fatalf("sqs rows after re-import = %d, want 1", n)
	}
}

func TestImportAWSExpansionResources(t *testing.T) {
	store := newTestStore(t)
	state := &State{Version: 4, Resources: []StateResource{
		{Mode: "managed", Type: "aws_ecr_repository", Name: "images", Instances: []StateInstance{{Attributes: map[string]any{"name": "images", "region": "us-east-1"}}}},
		{Mode: "managed", Type: "aws_cloudwatch_event_rule", Name: "orders", Instances: []StateInstance{{Attributes: map[string]any{"name": "orders", "region": "us-east-1"}}}},
		{Mode: "managed", Type: "aws_kinesis_stream", Name: "events", Instances: []StateInstance{{Attributes: map[string]any{"name": "events", "region": "us-east-1"}}}},
		{Mode: "managed", Type: "aws_sfn_state_machine", Name: "workflow", Instances: []StateInstance{{Attributes: map[string]any{"name": "workflow", "region": "us-east-1"}}}},
	}}
	result, err := Import(store, state)
	if err != nil {
		t.Fatalf("import AWS expansion: %v", err)
	}
	if result.Imported != 4 || len(result.Skipped) != 0 {
		t.Fatalf("import result: %+v", result)
	}
	for _, table := range []string{"aws_ecr_repositories", "aws_eventbridge_rules", "aws_kinesis_streams", "aws_sfn_state_machines"} {
		if count := countRows(t, store, table); count != 1 {
			t.Fatalf("%s rows = %d, want 1", table, count)
		}
	}
	exported, err := Export(store)
	if err != nil {
		t.Fatalf("export AWS expansion: %v", err)
	}
	types := map[string]bool{}
	for _, resource := range exported.Resources {
		types[resource.Type] = true
	}
	for _, want := range []string{"aws_ecr_repository", "aws_cloudwatch_event_rule", "aws_kinesis_stream", "aws_sfn_state_machine"} {
		if !types[want] {
			t.Fatalf("export missing %s: %+v", want, types)
		}
	}
}

func TestImportRegistryOnlyAWSExpansionResources(t *testing.T) {
	store := newTestStore(t)
	state := &State{Version: 4, Resources: []StateResource{
		{Mode: "managed", Type: "aws_apigatewayv2_api", Name: "orders", Instances: []StateInstance{{Attributes: map[string]any{"id": "api-123", "name": "orders", "region": "us-east-1"}}}},
		{Mode: "managed", Type: "aws_lb", Name: "edge", Instances: []StateInstance{{Attributes: map[string]any{"name": "edge", "region": "us-gov-west-1"}}}},
		{Mode: "managed", Type: "aws_glue_catalog_database", Name: "catalog", Instances: []StateInstance{{Attributes: map[string]any{"name": "catalog", "region": "cn-north-1"}}}},
		{Mode: "managed", Type: "aws_opensearch_domain", Name: "search", Instances: []StateInstance{{Attributes: map[string]any{"domain_name": "search", "region": "eu-west-1"}}}},
	}}
	result, err := Import(store, state)
	if err != nil {
		t.Fatalf("import registry-only AWS expansion: %v", err)
	}
	if result.Imported != 4 || len(result.Skipped) != 0 {
		t.Fatalf("import result: %+v", result)
	}
	wantIDs := []string{
		"aws/apigatewayv2/api/api-123@aws:us-east-1",
		"aws/elbv2/load-balancer/edge@aws-us-gov:us-gov-west-1",
		"aws/glue/database/catalog@aws-cn:cn-north-1",
		"aws/opensearch/domain/search@aws:eu-west-1",
	}
	for _, id := range wantIDs {
		if row, err := store.GetResource(id); err != nil || row == nil {
			t.Fatalf("qualified registry row %s: row=%v err=%v", id, row, err)
		}
	}
	exported, err := Export(store)
	if err != nil {
		t.Fatalf("export registry-only AWS expansion: %v", err)
	}
	types := map[string]bool{}
	for _, resource := range exported.Resources {
		types[resource.Type] = true
	}
	for _, want := range []string{"aws_apigatewayv2_api", "aws_lb", "aws_glue_catalog_database", "aws_opensearch_domain"} {
		if !types[want] {
			t.Fatalf("export missing %s: %+v", want, types)
		}
	}
}

func TestExportRoundTrip(t *testing.T) {
	store := newTestStore(t)
	state, err := ParseState(loadFixture(t))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, err := Import(store, state); err != nil {
		t.Fatalf("import: %v", err)
	}
	// Add an unmapped internal resource → null_resource on export.
	if err := store.RegisterResource(db.Resource{
		Provider: "aws", Service: "rds", Type: "db_instance", Name: "pg-main",
		Region: "us-east-1", Attributes: `{"engine":"postgres"}`,
	}); err != nil {
		t.Fatalf("register extra: %v", err)
	}

	exported, err := Export(store)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if exported.Version != 4 || exported.Serial != 1 || exported.TerraformVersion != "1.6.0" || exported.Lineage == "" {
		t.Fatalf("bad export header: %+v", exported)
	}
	gotTypes := map[string]string{}
	var nulls int
	for _, r := range exported.Resources {
		gotTypes[r.Type+"."+r.Name] = r.Provider
		if r.Type == "null_resource" {
			nulls++
			attrs := r.Instances[0].Attributes
			if attrs["engine"] != "postgres" || attrs["nimbus_id"] != "aws/rds/db_instance/pg-main" {
				t.Fatalf("null_resource attributes not preserved: %+v", attrs)
			}
		}
	}
	for _, k := range []string{
		"aws_s3_bucket.nimbus-assets", "aws_sqs_queue.jobs-queue",
		"azurerm_resource_group.core-rg", "google_storage_bucket.nimbus-backups",
	} {
		if _, ok := gotTypes[k]; !ok {
			t.Fatalf("missing exported resource %s (have %v)", k, gotTypes)
		}
	}
	if nulls != 1 {
		t.Fatalf("null_resource count = %d, want 1", nulls)
	}

	// Round-trip: re-import the exported state into a fresh store and
	// compare the mapped resource set.
	data, err := json.Marshal(exported)
	if err != nil {
		t.Fatalf("marshal export: %v", err)
	}
	fresh := newTestStore(t)
	st2, err := ParseState(data)
	if err != nil {
		t.Fatalf("re-parse export: %v", err)
	}
	res2, err := Import(fresh, st2)
	if err != nil {
		t.Fatalf("re-import: %v", err)
	}
	if res2.Imported != 4 || len(res2.Skipped) != 1 || res2.Skipped[0].Type != "null_resource" {
		t.Fatalf("re-import result = %+v", res2)
	}
	// Only terraform-mapped resources survive a round trip; null_resource
	// placeholders are skipped on re-import by design.
	setOf := func(s *db.Store) []string {
		rs, err := s.ListResources("", "")
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		var out []string
		for _, r := range rs {
			if lookupReverse(r.Provider, r.Service, r.Type) == nil {
				continue
			}
			out = append(out, db.ResourceID(r.Provider, r.Service, r.Type, r.Name))
		}
		sort.Strings(out)
		return out
	}
	a, b := setOf(store), setOf(fresh)
	if len(a) != len(b) {
		t.Fatalf("resource sets differ: %v vs %v", a, b)
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("resource sets differ: %v vs %v", a, b)
		}
	}
}

func TestHTTPImportExport(t *testing.T) {
	store := newTestStore(t)
	mux := http.NewServeMux()
	RegisterRoutes(mux, store)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/api/v1/terraform/import", "application/json", bytes.NewReader(loadFixture(t)))
	if err != nil {
		t.Fatalf("post import: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("import status = %d", resp.StatusCode)
	}
	var body ImportResult
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode import response: %v", err)
	}
	if body.Imported != 4 || len(body.Skipped) != 1 || len(body.Resources) != 4 {
		t.Fatalf("import response = %+v", body)
	}

	resp2, err := http.Get(srv.URL + "/api/v1/terraform/export")
	if err != nil {
		t.Fatalf("get export: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("export status = %d", resp2.StatusCode)
	}
	if cd := resp2.Header.Get("Content-Disposition"); cd != `attachment; filename="nimbus.tfstate"` {
		t.Fatalf("content-disposition = %q", cd)
	}
	var st State
	if err := json.NewDecoder(resp2.Body).Decode(&st); err != nil {
		t.Fatalf("decode export: %v", err)
	}
	if len(st.Resources) != 4 {
		t.Fatalf("export resources = %d, want 4", len(st.Resources))
	}

	// Invalid JSON → 400, never a crash.
	resp3, err := http.Post(srv.URL+"/api/v1/terraform/import", "application/json", bytes.NewReader([]byte("{nope")))
	if err != nil {
		t.Fatalf("post bad import: %v", err)
	}
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad import status = %d", resp3.StatusCode)
	}
}

func TestHTTPValidationAndImportDiagnostics(t *testing.T) {
	store := newTestStore(t)
	var logBuffer bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuffer, nil))
	mux := http.NewServeMux()
	RegisterRoutes(mux, store, logger)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	state := []byte(`{
		"version":4,
		"resources":[
			{"module":"module.storage","mode":"managed","type":"aws_s3_bucket","name":"assets","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"bucket":"assets","secret_note":"must-not-be-logged"}}]},
			{"mode":"managed","type":"github_repository","name":"nimbus","provider":"provider[\"registry.terraform.io/integrations/github\"]","instances":[{"attributes":{"name":"nimbus"}}]},
			{"mode":"data","type":"aws_caller_identity","name":"current","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"account_id":"123456789012"}}]}
		]
	}`)

	validateResponse, err := http.Post(srv.URL+"/api/v1/terraform/validate", "application/json", bytes.NewReader(state))
	if err != nil {
		t.Fatalf("post validation: %v", err)
	}
	defer validateResponse.Body.Close()
	if validateResponse.StatusCode != http.StatusOK {
		t.Fatalf("validation status = %d", validateResponse.StatusCode)
	}
	var validation ValidationResult
	if err := json.NewDecoder(validateResponse.Body).Decode(&validation); err != nil {
		t.Fatalf("decode validation: %v", err)
	}
	if validation.Supported != 1 || validation.Unsupported != 1 || validation.Ignored != 1 || !validation.CanImport {
		t.Fatalf("validation response = %+v", validation)
	}
	if countRows(t, store, "resources") != 0 {
		t.Fatal("validation mutated emulator state")
	}

	importResponse, err := http.Post(srv.URL+"/api/v1/terraform/import", "application/json", bytes.NewReader(state))
	if err != nil {
		t.Fatalf("post import: %v", err)
	}
	defer importResponse.Body.Close()
	if importResponse.StatusCode != http.StatusOK {
		t.Fatalf("import status = %d", importResponse.StatusCode)
	}
	var result ImportResult
	if err := json.NewDecoder(importResponse.Body).Decode(&result); err != nil {
		t.Fatalf("decode import: %v", err)
	}
	if result.Imported != 1 || result.Ignored != 1 || len(result.Skipped) != 1 || result.Validation == nil || len(result.Logs) != 5 {
		t.Fatalf("import diagnostics = %+v", result)
	}
	if skipped := result.Skipped[0]; skipped.Address != "github_repository.nimbus" || skipped.Provider != "github" || skipped.Instances != 1 || skipped.Reason == "" {
		t.Fatalf("skipped resource = %+v", skipped)
	}
	if result.Logs[len(result.Logs)-1].Action != "completed" {
		t.Fatalf("last import log = %+v", result.Logs[len(result.Logs)-1])
	}
	logs := logBuffer.String()
	for _, want := range []string{"terraform state validation completed", "terraform state import started", "terraform state resource skipped", "github_repository.nimbus", "terraform state import completed"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("server logs missing %q:\n%s", want, logs)
		}
	}
	if strings.Contains(logs, "must-not-be-logged") {
		t.Fatalf("state attributes leaked into server logs:\n%s", logs)
	}
}

func TestSanitizeTFName(t *testing.T) {
	for in, want := range map[string]string{
		"my-bucket":   "my-bucket",
		"with space":  "with_space",
		"9lives":      "_9lives",
		"a.b/c":       "a_b_c",
		"":            "resource",
		"plain_name1": "plain_name1",
	} {
		if got := sanitizeTFName(in); got != want {
			t.Fatalf("sanitizeTFName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTerraformAWSModulesHighCompatibility(t *testing.T) {
	// Comprehensive validation for popular Terraform AWS Modules:
	// s3-bucket, vpc, security-group, sqs, sns, lambda, kms, route53,
	// alb, ec2-instance, dynamodb-table, cloudfront, autoscaling, ecr,
	// secrets-manager, opensearch, eks, acm.
	// Verifies each module achieves >= 90% compatibility with Nimbus.
	moduleResources := map[string][]string{
		"s3-bucket": {
			"aws_s3_bucket", "aws_s3_bucket_accelerate_configuration", "aws_s3_bucket_acl",
			"aws_s3_bucket_analytics_configuration", "aws_s3_bucket_cors_configuration",
			"aws_s3_bucket_intelligent_tiering_configuration", "aws_s3_bucket_inventory",
			"aws_s3_bucket_lifecycle_configuration", "aws_s3_bucket_logging",
			"aws_s3_bucket_metadata_configuration", "aws_s3_bucket_metric",
			"aws_s3_bucket_object_lock_configuration", "aws_s3_bucket_ownership_controls",
			"aws_s3_bucket_policy", "aws_s3_bucket_public_access_block",
			"aws_s3_bucket_replication_configuration", "aws_s3_bucket_request_payment_configuration",
			"aws_s3_bucket_server_side_encryption_configuration", "aws_s3_bucket_versioning",
			"aws_s3_bucket_website_configuration", "aws_s3_directory_bucket",
		},
		"vpc": {
			"aws_cloudwatch_log_group", "aws_customer_gateway", "aws_db_subnet_group",
			"aws_default_network_acl", "aws_default_route_table", "aws_default_security_group",
			"aws_default_vpc", "aws_egress_only_internet_gateway", "aws_eip",
			"aws_elasticache_subnet_group", "aws_flow_log", "aws_iam_policy", "aws_iam_role",
			"aws_iam_role_policy_attachment", "aws_internet_gateway", "aws_nat_gateway",
			"aws_network_acl", "aws_network_acl_rule", "aws_redshift_subnet_group", "aws_route",
			"aws_route_table", "aws_route_table_association", "aws_subnet", "aws_vpc",
			"aws_vpc_block_public_access_exclusion", "aws_vpc_block_public_access_options",
			"aws_vpc_dhcp_options", "aws_vpc_dhcp_options_association",
			"aws_vpc_ipv4_cidr_block_association", "aws_vpn_gateway",
			"aws_vpn_gateway_attachment", "aws_vpn_gateway_route_propagation",
		},
		"security-group": {
			"aws_security_group", "aws_security_group_rule",
		},
		"sqs": {
			"aws_sqs_queue", "aws_sqs_queue_policy", "aws_sqs_queue_redrive_allow_policy", "aws_sqs_queue_redrive_policy",
		},
		"sns": {
			"aws_sns_topic", "aws_sns_topic_data_protection_policy", "aws_sns_topic_policy", "aws_sns_topic_subscription",
		},
		"lambda": {
			"aws_cloudwatch_log_group", "aws_iam_role", "aws_iam_role_policy",
			"aws_iam_role_policy_attachment", "aws_lambda_event_source_mapping",
			"aws_lambda_function", "aws_lambda_function_event_invoke_config",
			"aws_lambda_function_recursion_config", "aws_lambda_function_url",
			"aws_lambda_layer_version", "aws_lambda_permission",
			"aws_lambda_provisioned_concurrency_config", "aws_s3_object",
		},
		"kms": {
			"aws_kms_alias", "aws_kms_external_key", "aws_kms_grant", "aws_kms_key",
			"aws_kms_replica_external_key", "aws_kms_replica_key",
		},
		"route53": {
			"aws_route53_hosted_zone_dnssec", "aws_route53_key_signing_key", "aws_route53_record",
			"aws_route53_vpc_association_authorization", "aws_route53_zone",
		},
		"alb": {
			"aws_lambda_permission", "aws_lb", "aws_lb_listener", "aws_lb_listener_certificate",
			"aws_lb_listener_rule", "aws_lb_target_group", "aws_lb_target_group_attachment",
			"aws_route53_record", "aws_security_group", "aws_vpc_security_group_egress_rule",
			"aws_vpc_security_group_ingress_rule", "aws_wafv2_web_acl_association",
		},
		"ec2-instance": {
			"aws_ebs_volume", "aws_ec2_tag", "aws_eip", "aws_iam_instance_profile",
			"aws_iam_role", "aws_iam_role_policy_attachment", "aws_instance", "aws_security_group",
			"aws_spot_instance_request", "aws_volume_attachment", "aws_vpc_security_group_egress_rule",
			"aws_vpc_security_group_ingress_rule",
		},
		"dynamodb-table": {
			"aws_appautoscaling_policy", "aws_appautoscaling_target", "aws_dynamodb_resource_policy",
			"aws_dynamodb_table",
		},
		"cloudfront": {
			"aws_cloudfront_cache_policy", "aws_cloudfront_connection_function", "aws_cloudfront_distribution",
			"aws_cloudfront_function", "aws_cloudfront_monitoring_subscription", "aws_cloudfront_origin_access_control",
			"aws_cloudfront_origin_request_policy", "aws_cloudfront_response_headers_policy", "aws_cloudfront_vpc_origin",
			"aws_cloudwatch_log_delivery", "aws_cloudwatch_log_delivery_destination", "aws_cloudwatch_log_delivery_source",
		},
		"autoscaling": {
			"aws_autoscaling_group", "aws_autoscaling_policy", "aws_autoscaling_schedule",
			"aws_autoscaling_traffic_source_attachment", "aws_iam_instance_profile", "aws_iam_role",
			"aws_iam_role_policy_attachment", "aws_launch_template",
		},
		"ecr": {
			"aws_ecr_lifecycle_policy", "aws_ecr_pull_through_cache_rule", "aws_ecr_registry_policy",
			"aws_ecr_registry_scanning_configuration", "aws_ecr_replication_configuration", "aws_ecr_repository",
			"aws_ecr_repository_policy", "aws_ecrpublic_repository", "aws_ecrpublic_repository_policy",
		},
		"secrets-manager": {
			"aws_secretsmanager_secret", "aws_secretsmanager_secret_policy", "aws_secretsmanager_secret_rotation",
			"aws_secretsmanager_secret_version",
		},
		"opensearch": {
			"aws_cloudwatch_log_group", "aws_cloudwatch_log_resource_policy", "aws_opensearch_domain",
			"aws_opensearch_domain_policy", "aws_opensearch_domain_saml_options", "aws_opensearch_outbound_connection",
			"aws_opensearch_package_association", "aws_opensearch_vpc_endpoint", "aws_security_group",
			"aws_vpc_security_group_egress_rule", "aws_vpc_security_group_ingress_rule",
		},
		"eks": {
			"aws_cloudwatch_log_group", "aws_ec2_tag", "aws_eks_access_entry", "aws_eks_access_policy_association",
			"aws_eks_addon", "aws_eks_cluster", "aws_eks_identity_provider_config", "aws_iam_openid_connect_provider",
			"aws_iam_policy", "aws_iam_role", "aws_iam_role_policy_attachment", "aws_security_group",
			"aws_security_group_rule",
		},
		"acm": {
			"aws_acm_certificate", "aws_acm_certificate_validation", "aws_route53_record",
		},
		// --- Azure DevOps & SRE Core Modules ---
		"azure-vnet": {
			"azurerm_virtual_network", "azurerm_subnet", "azurerm_subnet_network_security_group_association",
			"azurerm_subnet_route_table_association", "azurerm_virtual_network_dns_servers",
		},
		"azure-aks": {
			"azurerm_kubernetes_cluster", "azurerm_kubernetes_cluster_node_pool", "azurerm_log_analytics_workspace",
			"azurerm_log_analytics_solution", "azurerm_monitor_data_collection_rule",
			"azurerm_monitor_data_collection_rule_association", "azurerm_role_assignment",
		},
		"azure-nsg": {
			"azurerm_network_security_group", "azurerm_network_security_rule",
		},
		"azure-lb": {
			"azurerm_lb", "azurerm_lb_backend_address_pool", "azurerm_lb_probe", "azurerm_lb_rule",
			"azurerm_lb_nat_rule", "azurerm_public_ip",
		},
		"azure-postgresql": {
			"azurerm_postgresql_server", "azurerm_postgresql_database", "azurerm_postgresql_firewall_rule",
			"azurerm_postgresql_configuration", "azurerm_postgresql_virtual_network_rule",
		},
		"azure-keyvault": {
			"azurerm_key_vault", "azurerm_key_vault_key", "azurerm_key_vault_secret",
			"azurerm_key_vault_certificate", "azurerm_key_vault_certificate_contacts",
		},

		// --- GCP DevOps & SRE Core Modules ---
		"gcp-storage": {
			"google_storage_bucket", "google_storage_bucket_object", "google_storage_bucket_iam_binding",
			"google_storage_bucket_iam_member", "google_storage_hmac_key",
		},
		"gcp-gke": {
			"google_container_cluster", "google_container_node_pool", "google_compute_firewall",
			"google_service_account", "google_project_iam_member",
		},
		"gcp-pubsub": {
			"google_pubsub_topic", "google_pubsub_topic_iam_member", "google_pubsub_subscription",
			"google_pubsub_subscription_iam_member", "google_pubsub_schema",
		},
		"gcp-network": {
			"google_compute_network", "google_compute_subnetwork", "google_compute_firewall",
			"google_compute_route", "google_compute_router", "google_compute_router_nat",
			"google_compute_address", "google_compute_global_address",
		},
		"gcp-sql": {
			"google_sql_database_instance", "google_sql_database", "google_sql_user",
		},
		"gcp-kms": {
			"google_kms_key_ring", "google_kms_crypto_key", "google_kms_crypto_key_iam_binding",
		},
		"gcp-service-accounts": {
			"google_service_account", "google_service_account_key", "google_project_iam_member",
			"google_organization_iam_member", "google_billing_account_iam_member",
		},
	}

	for mod, types := range moduleResources {
		st := &State{Version: 4}
		for _, typ := range types {
			st.Resources = append(st.Resources, StateResource{
				Mode: "managed",
				Type: typ,
				Name: "test",
				Instances: []StateInstance{
					{Attributes: map[string]any{"name": "test"}},
				},
			})
		}
		val := ValidateState(st)
		pct := float64(val.Supported) * 100.0 / float64(val.Total)
		if pct < 90.0 {
			t.Errorf("module %s compatibility is %.1f%% (%d/%d), expected >= 90.0%%",
				mod, pct, val.Supported, val.Total)
		}
	}
}
