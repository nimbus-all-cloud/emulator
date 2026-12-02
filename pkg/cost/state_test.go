package cost

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/aws"
	"github.com/nimbus-all-cloud/emulator/pkg/azure"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/gcp"
	"github.com/nimbus-all-cloud/emulator/pkg/terraform"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

func openStateStore(t *testing.T) *db.Store {
	t.Helper()
	st, err := db.Open(db.Config{SQLitePath: filepath.Join(t.TempDir(), "cost-state-test.db")})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.ApplyMigrations(nil); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	// The .tfstate objects live in the provider emulation object stores, so
	// the state estimator needs the real aws/gcp/azure service migrations.
	deps := gateway.Deps{Store: st}
	services := append(aws.Services(deps), append(gcp.Services(deps), azure.Services(deps)...)...)
	var migrations []db.Migration
	for _, svc := range services {
		migrations = append(migrations, svc.Migrations()...)
	}
	if err := st.ApplyMigrations(migrations); err != nil {
		t.Fatalf("apply provider migrations: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func seedObject(t *testing.T, st *db.Store, provider, bucket, key string, data []byte) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	switch provider {
	case "aws":
		_, err := st.DB().Exec(st.Rebind(
			`INSERT INTO aws_s3_objects (workspace, bucket, key, version_id, data, size, etag, content_type, metadata, is_delete_marker, created_at, updated_at)
			 VALUES (?, ?, ?, '', ?, ?, '', 'application/json', '{}', 0, ?, ?)`),
			workspacectx.DefaultName, bucket, key, data, len(data), now, now)
		if err != nil {
			t.Fatalf("seed s3 object: %v", err)
		}
	case "gcp":
		_, err := st.DB().Exec(st.Rebind(
			`INSERT INTO gcp_gcs_objects (workspace, bucket, name, content_type, size, md5, content, metadata, created_at, updated_at)
			 VALUES (?, ?, ?, 'application/json', ?, '', ?, '{}', ?, ?)`),
			workspacectx.DefaultName, bucket, key, len(data), data, now, now)
		if err != nil {
			t.Fatalf("seed gcs object: %v", err)
		}
	case "azure":
		_, err := st.DB().Exec(st.Rebind(
			`INSERT INTO azure_blobs (workspace, container, name, content_type, content, metadata, created_at, updated_at)
			 VALUES (?, ?, ?, 'application/json', ?, '{}', ?, ?)`),
			workspacectx.DefaultName, bucket, key, data, now, now)
		if err != nil {
			t.Fatalf("seed azure blob: %v", err)
		}
	default:
		t.Fatalf("unknown seed provider %q", provider)
	}
}

func stateFixture(provider string) []byte {
	switch provider {
	case "aws":
		return []byte(`{
  "version": 4,
  "terraform_version": "1.6.0",
  "serial": 1,
  "lineage": "aws",
  "outputs": {},
  "resources": [
    {
      "mode": "managed",
      "type": "aws_s3_bucket",
      "name": "assets",
      "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
      "instances": [
        { "schema_version": 0, "attributes": { "id": "nimbus-assets", "bucket": "nimbus-assets", "region": "us-east-1" } }
      ]
    },
    {
      "mode": "managed",
      "type": "aws_sqs_queue",
      "name": "jobs",
      "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
      "instances": [
        { "schema_version": 0, "attributes": { "id": "q-1", "name": "jobs-queue", "region": "us-east-1" } }
      ]
    },
    {
      "mode": "managed",
      "type": "aws_ec2_instance",
      "name": "unsupported_box",
      "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
      "instances": [
        { "schema_version": 1, "attributes": { "id": "i-012345678", "instance_type": "t3.micro" } }
      ]
    }
  ]
}`)
	case "azure":
		return []byte(`{
  "version": 4,
  "terraform_version": "1.6.0",
  "serial": 2,
  "lineage": "azure",
  "outputs": {},
  "resources": [
    {
      "mode": "managed",
      "type": "azurerm_storage_container",
      "name": "docs",
      "provider": "provider[\"registry.terraform.io/hashicorp/azurerm\"]",
      "instances": [
        { "schema_version": 0, "attributes": { "id": "mc", "name": "mydocs", "location": "eastus", "resource_group_name": "rg" } }
      ]
    }
  ]
}`)
	case "gcp":
		return []byte(`{
  "version": 4,
  "terraform_version": "1.6.0",
  "serial": 3,
  "lineage": "gcp",
  "outputs": {},
  "resources": [
    {
      "mode": "managed",
      "type": "google_storage_bucket",
      "name": "backups",
      "provider": "provider[\"registry.terraform.io/hashicorp/google\"]",
      "instances": [
        { "schema_version": 0, "attributes": { "id": "nb", "name": "nimbus-backups", "location": "us-central1" } }
      ]
    }
  ]
}`)
	}
	return nil
}

func seedAllProviders(t *testing.T, st *db.Store) {
	t.Helper()
	seedObject(t, st, "aws", "tf-state", "env/prod/terraform.tfstate", stateFixture("aws"))
	seedObject(t, st, "azure", "tf-state", "prod/terraform.tfstate", stateFixture("azure"))
	seedObject(t, st, "gcp", "tf-state", "prod/state/terraform.tfstate", stateFixture("gcp"))
}

func TestEstimateStateFromObjectStores(t *testing.T) {
	st := openStateStore(t)
	seedAllProviders(t, st)

	est, err := EstimateStateBreakdown(context.Background(), st, []StateSource{
		{Provider: "aws", Bucket: "tf-state", Key: "env/prod/terraform.tfstate"},
		{Provider: "azure", Bucket: "tf-state", Key: "prod/terraform.tfstate"},
		{Provider: "gcp", Bucket: "tf-state", Key: "prod/state/terraform.tfstate"},
	})
	if err != nil {
		t.Fatalf("EstimateStateBreakdown: %v", err)
	}

	// aws s3 (0.115) + sqs (0.40) + azure blob (0.092) + gcp storage (0.10)
	if got, want := est.Breakdown.TotalMonthly, 0.707; got != want {
		t.Fatalf("total_monthly = %v, want %v", got, want)
	}
	if got, want := est.Breakdown.PerProvider["aws"], 0.515; got != want {
		t.Fatalf("per_provider[aws] = %v, want %v", got, want)
	}
	if got, want := est.Breakdown.PerProvider["azure"], 0.092; got != want {
		t.Fatalf("per_provider[azure] = %v, want %v", got, want)
	}
	if got, want := est.Breakdown.PerProvider["gcp"], 0.10; got != want {
		t.Fatalf("per_provider[gcp] = %v, want %v", got, want)
	}

	if len(est.StateFiles) != 3 {
		t.Fatalf("state_files = %d, want 3", len(est.StateFiles))
	}
	for _, f := range est.StateFiles {
		if f.Monthly <= 0 {
			t.Fatalf("state file %s/%s monthly = %v, want > 0", f.Bucket, f.Key, f.Monthly)
		}
		if f.Bytes <= 0 {
			t.Fatalf("state file %s bytes = %d, want > 0", f.Key, f.Bytes)
		}
	}

	// 4 priced resource rows in the aggregate breakdown
	if len(est.Breakdown.PerResource) != 4 {
		t.Fatalf("per_resource len = %d, want 4 (%+v)", len(est.Breakdown.PerResource), est.Breakdown.PerResource)
	}

	// aws file skipped the unsupported aws_ec2_instance block
	awsFile := est.StateFiles[0]
	var unmapped []string
	for _, s := range awsFile.Skipped {
		unmapped = append(unmapped, s.Type)
	}
	if len(awsFile.Skipped) != 1 || awsFile.Skipped[0].Type != "aws_ec2_instance" {
		t.Fatalf("aws skipped = %+v, want only aws_ec2_instance", awsFile.Skipped)
	}
	if awsFile.Resources != 2 {
		t.Fatalf("aws resources = %d, want 2", awsFile.Resources)
	}
	if got, want := awsFile.Monthly, 0.515; got != want {
		t.Fatalf("aws file monthly = %v, want %v", got, want)
	}
}

func TestEstimateStateDoesNotMutateRegistry(t *testing.T) {
	st := openStateStore(t)
	seedAllProviders(t, st)

	if _, err := EstimateStateBreakdown(context.Background(), st, []StateSource{
		{Provider: "aws", Bucket: "tf-state", Key: "env/prod/terraform.tfstate"},
	}); err != nil {
		t.Fatalf("EstimateStateBreakdown: %v", err)
	}

	resources, err := st.ListResources("", "")
	if err != nil {
		t.Fatalf("list resources: %v", err)
	}
	if len(resources) != 0 {
		t.Fatalf("estimate mutated the resources registry: %d rows, want 0", len(resources))
	}
	// terraform primary tables must stay untouched too: no azure container row
	rows, err := st.DB().Query(st.Rebind(`SELECT COUNT(1) FROM azure_blob_containers`))
	if err != nil {
		t.Fatalf("count azure containers: %v", err)
	}
	defer rows.Close()
	if rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil || n != 0 {
			t.Fatalf("estimate mutated azure_blob_containers: n=%d err=%v", n, err)
		}
	}
}

func TestEstimateStateNotFoundAndValidation(t *testing.T) {
	st := openStateStore(t)
	seedAllProviders(t, st)

	// Missing object: reported as a skipped source, not a failure.
	est, err := EstimateStateBreakdown(context.Background(), st, []StateSource{
		{Provider: "aws", Bucket: "tf-state", Key: "missing.tfstate"},
	})
	if err != nil {
		t.Fatalf("EstimateStateBreakdown: %v", err)
	}
	if est.Breakdown.TotalMonthly != 0 {
		t.Fatalf("total = %v, want 0", est.Breakdown.TotalMonthly)
	}
	if len(est.StateFiles) != 1 || len(est.StateFiles[0].Skipped) != 1 {
		t.Fatalf("state_files = %+v, want one skipped not-found source", est.StateFiles)
	}
	if !strings.Contains(est.StateFiles[0].Skipped[0].Reason, "failed to fetch") {
		t.Fatalf("reason = %q, want fetch failure", est.StateFiles[0].Skipped[0].Reason)
	}

	// No sources.
	if _, err := EstimateStateBreakdown(context.Background(), st, nil); err == nil {
		t.Fatal("nil sources: expected error")
	}

	// Unknown provider: reported as a per-source fetch failure, not a crash.
	est, err = EstimateStateBreakdown(context.Background(), st, []StateSource{
		{Provider: "oci", Bucket: "b", Key: "k"},
	})
	if err != nil {
		t.Fatalf("EstimateStateBreakdown(oci): %v", err)
	}
	if len(est.StateFiles) != 1 || len(est.StateFiles[0].Skipped) != 1 ||
		!strings.Contains(est.StateFiles[0].Skipped[0].Reason, "unsupported provider") {
		t.Fatalf("oci state_files = %+v, want fetch failure", est.StateFiles)
	}
}

func TestEstimateStateInvalidStateJSON(t *testing.T) {
	st := openStateStore(t)
	seedObject(t, st, "aws", "tf-state", "broken.tfstate", []byte(`{"version": not valid json`))

	est, err := EstimateStateBreakdown(context.Background(), st, []StateSource{
		{Provider: "aws", Bucket: "tf-state", Key: "broken.tfstate"},
	})
	if err != nil {
		t.Fatalf("EstimateStateBreakdown: %v", err)
	}
	if est.Breakdown.TotalMonthly != 0 {
		t.Fatalf("total = %v, want 0", est.Breakdown.TotalMonthly)
	}
	if len(est.StateFiles[0].Skipped) != 1 || !strings.Contains(est.StateFiles[0].Skipped[0].Reason, "invalid state JSON") {
		t.Fatalf("skipped = %+v, want invalid-state report", est.StateFiles[0].Skipped)
	}
}

func TestEstimateStateHTTPRoutes(t *testing.T) {
	st := openStateStore(t)
	seedAllProviders(t, st)

	mux := http.NewServeMux()
	RegisterRoutes(mux, st)

	// state-files listing
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/cost/state-files?provider=aws&bucket=tf-state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("state-files status = %d body=%s", rec.Code, rec.Body)
	}
	var listing struct {
		Provider string        `json:"provider"`
		Bucket   string        `json:"bucket"`
		Objects  []StateObject `json:"objects"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listing); err != nil {
		t.Fatalf("state-files decode: %v", err)
	}
	if listing.Provider != "aws" || listing.Bucket != "tf-state" {
		t.Fatalf("listing = %+v", listing)
	}
	var keys []string
	for _, o := range listing.Objects {
		keys = append(keys, o.Key)
	}
	if len(keys) != 1 || keys[0] != "env/prod/terraform.tfstate" {
		t.Fatalf("listed keys = %v, want [env/prod/terraform.tfstate]", keys)
	}

	// missing bucket param -> 400
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/cost/state-files?provider=aws", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("state-files missing bucket status = %d, want 400", rec.Code)
	}

	// estimate-state
	body := `{"sources":[
		{"provider":"aws","bucket":"tf-state","key":"env/prod/terraform.tfstate"},
		{"provider":"gcp","bucket":"tf-state","key":"prod/state/terraform.tfstate"},
		{"provider":"azure","bucket":"tf-state","key":"prod/terraform.tfstate"}
	]}`
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/v1/cost/estimate-state", bytes.NewBufferString(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("estimate-state status = %d body=%s", rec.Code, rec.Body)
	}
	var est StateEstimate
	if err := json.Unmarshal(rec.Body.Bytes(), &est); err != nil {
		t.Fatalf("estimate-state decode: %v", err)
	}
	if got, want := est.Breakdown.TotalMonthly, 0.707; got != want {
		t.Fatalf("estimate-state total = %v, want %v", got, want)
	}
	if len(est.StateFiles) != 3 || len(est.Breakdown.PerResource) != 4 {
		t.Fatalf("estimate-state result = files:%d resources:%d, want 3/4",
			len(est.StateFiles), len(est.Breakdown.PerResource))
	}

	// empty / malformed bodies -> 400
	for _, bad := range []string{`{"sources":[]}`, `{"sources":[{"provider":"aws"}]}`, `not json`} {
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/v1/cost/estimate-state", bytes.NewBufferString(bad)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("estimate-state bad body %q status = %d, want 400", bad, rec.Code)
		}
	}
}

func TestResourcesFromStateReadOnlyMapping(t *testing.T) {
	st, err := terraform.ParseState(stateFixture("aws"))
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	resources, skipped := terraform.ResourcesFromState(st)
	if len(resources) != 2 {
		t.Fatalf("resources = %d, want 2", len(resources))
	}
	if resources[0].Provider != "aws" || resources[0].Service != "s3" || resources[0].Type != "bucket" {
		t.Fatalf("resource[0] = %+v", resources[0])
	}
	if resources[0].Name != "nimbus-assets" {
		t.Fatalf("resource[0].name = %q, want nimbus-assets", resources[0].Name)
	}
	if len(skipped) != 1 || skipped[0].Type != "aws_ec2_instance" {
		t.Fatalf("skipped = %+v, want only aws_ec2_instance", skipped)
	}
}
