package cost

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

func openStore(t *testing.T) *db.Store {
	t.Helper()
	st, err := db.Open(db.Config{SQLitePath: filepath.Join(t.TempDir(), "cost-test.db")})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.ApplyMigrations(nil); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func seed(t *testing.T, st *db.Store) {
	t.Helper()
	for _, r := range []db.Resource{
		{Provider: "aws", Service: "s3", Type: "bucket", Name: "assets", Region: "us-east-1"},
		{Provider: "aws", Service: "ec2", Type: "instance", Name: "i-abc123", Region: "us-east-1",
			Attributes: `{"instanceType":"t3.micro"}`},
		{Provider: "azure", Service: "aks", Type: "aks_cluster", Name: "prod", Region: "eastus"},
		{Provider: "gcp", Service: "sql", Type: "sql_instance", Name: "pg1", Region: "us-central1",
			Attributes: `{"databaseVersion":"POSTGRES_15"}`},
	} {
		if err := st.RegisterResource(r); err != nil {
			t.Fatalf("register %s/%s: %v", r.Provider, r.Name, err)
		}
	}
}

func TestLoadPricingEmbedded(t *testing.T) {
	if err := LoadPricing(); err != nil {
		t.Fatalf("LoadPricing: %v", err)
	}
	for _, provider := range []string{"aws", "azure", "gcp"} {
		tbl := PricingTable(provider)
		if len(tbl[provider]) == 0 {
			t.Fatalf("pricing table for %s is empty", provider)
		}
	}
	// spot-check size variants
	p, ok := lookupPrice("aws", "ec2", "instance", "t3.micro")
	if !ok || p.USD != 0.0104 || p.Unit != UnitHour {
		t.Fatalf("ec2 t3.micro lookup = %+v ok=%v", p, ok)
	}
	p, ok = lookupPrice("aws", "rds", "db_instance", "postgres")
	if !ok || p.Unit != UnitHour {
		t.Fatalf("rds postgres lookup = %+v ok=%v", p, ok)
	}
	for _, resource := range []struct{ service, typ string }{
		{"apigateway", "rest-api"}, {"apigatewayv2", "api"},
		{"elbv2", "load-balancer"}, {"elbv2", "target-group"},
		{"route53", "hosted-zone"}, {"cloudfront", "distribution"},
		{"acm", "certificate"}, {"autoscaling", "auto-scaling-group"},
		{"cloudformation", "stack"}, {"dynamodbstreams", "stream"},
		{"firehose", "delivery-stream"}, {"ses", "identity"},
		{"sesv2", "email-identity"}, {"kafka", "cluster"},
		{"glue", "database"}, {"glue", "table"},
		{"athena", "workgroup"}, {"ebs", "snapshot"},
		{"efs", "file-system"}, {"emr", "cluster"},
		{"elasticache", "cache-cluster"}, {"opensearch", "domain"},
		{"cognito", "user-pool"}, {"appsync", "graphql-api"},
		{"cloudmap", "service"}, {"appconfig", "application"},
		{"backup", "backup-vault"}, {"cloudtrail", "trail"},
		{"config", "configuration-recorder"}, {"resourcegroups", "group"},
		{"cloudcontrol", "resource"}, {"inspector2", "filter"},
		{"organizations", "organizational-unit"}, {"account", "alternate-contact"},
		{"bedrock", "guardrail"}, {"iot", "thing"},
		{"scheduler", "schedule"}, {"transfer", "server"},
		{"batch", "compute-environment"}, {"dsql", "cluster"},
		{"rdsdata", "statement"}, {"s3tables", "table-bucket"},
		{"s3files", "file-system"}, {"waf", "web-acl"},
	} {
		if _, ok := lookupPrice("aws", resource.service, resource.typ, ""); !ok {
			t.Errorf("missing AWS expansion pricing for %s.%s", resource.service, resource.typ)
		}
	}
}

func TestScanBreakdown(t *testing.T) {
	st := openStore(t)
	seed(t, st)

	b, err := Scan(st)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if b.TotalMonthly <= 0 {
		t.Fatalf("total_monthly = %v, want > 0", b.TotalMonthly)
	}
	for _, provider := range []string{"aws", "azure", "gcp"} {
		if b.PerProvider[provider] <= 0 {
			t.Fatalf("per_provider[%s] = %v, want > 0 (full: %v)", provider, b.PerProvider[provider], b.PerProvider)
		}
	}
	// per-provider split must sum back to the total
	sum := 0.0
	for _, v := range b.PerProvider {
		sum += v
	}
	if diff := sum - b.TotalMonthly; diff > 0.001 || diff < -0.001 {
		t.Fatalf("per_provider sum %v != total %v", sum, b.TotalMonthly)
	}
	// aws = s3 bucket (5GB * 0.023 = 0.115) + ec2 t3.micro (0.0104 * 730 = 7.592)
	if want := 0.115 + 7.592; b.PerProvider["aws"] != want {
		t.Fatalf("per_provider[aws] = %v, want %v", b.PerProvider["aws"], want)
	}
	if len(b.PerResource) != 4 {
		t.Fatalf("per_resource len = %d, want 4", len(b.PerResource))
	}
	// GCP size variant: POSTGRES_15 should resolve sql.sql_instance:postgres
	var gcpSQL *ResourceCost
	for i := range b.PerResource {
		if b.PerResource[i].Provider == "gcp" {
			gcpSQL = &b.PerResource[i]
		}
	}
	if gcpSQL == nil || gcpSQL.Monthly != round4(0.015*730) {
		t.Fatalf("gcp sql resource = %+v, want monthly %v", gcpSQL, round4(0.015*730))
	}

	// cost_monthly persisted back into the registry
	for _, rc := range b.PerResource {
		row, err := st.GetResource(rc.ID)
		if err != nil || row == nil {
			t.Fatalf("get resource %s: row=%v err=%v", rc.ID, row, err)
		}
		if row.CostMonthly != rc.Monthly {
			t.Fatalf("resource %s cost_monthly = %v, want %v", rc.ID, row.CostMonthly, rc.Monthly)
		}
	}
}

func TestScanUnknownResourceZero(t *testing.T) {
	st := openStore(t)
	if err := st.RegisterResource(db.Resource{
		Provider: "aws", Service: "mystery", Type: "widget", Name: "w1",
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	b, err := Scan(st)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if b.TotalMonthly != 0 || len(b.PerResource) != 1 {
		t.Fatalf("breakdown = %+v", b)
	}
	if !strings.Contains(b.PerResource[0].Notes, "no pricing entry") {
		t.Fatalf("notes = %q", b.PerResource[0].Notes)
	}
}

func TestRegisterExtraPricing(t *testing.T) {
	st := openStore(t)
	RegisterExtraPricing("aws", map[string]Price{
		"ec2.instance:t3.large": {Unit: UnitHour, USD: 0.0832, Notes: "override"},
	})
	if err := st.RegisterResource(db.Resource{
		Provider: "aws", Service: "ec2", Type: "instance", Name: "i-big",
		Attributes: `{"instanceType":"t3.large"}`,
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	b, err := Scan(st)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if want := round4(0.0832 * 730); b.PerResource[0].Monthly != want {
		t.Fatalf("monthly = %v, want %v", b.PerResource[0].Monthly, want)
	}
	// extra pricing survives an explicit reload
	if err := LoadPricing(); err != nil {
		t.Fatalf("LoadPricing: %v", err)
	}
	p, ok := lookupPrice("aws", "ec2", "instance", "t3.large")
	if !ok || p.USD != 0.0832 {
		t.Fatalf("override lost after reload: %+v ok=%v", p, ok)
	}
}

func TestHTTPSummaryAndExport(t *testing.T) {
	st := openStore(t)
	seed(t, st)

	mux := http.NewServeMux()
	RegisterRoutes(mux, st)

	// summary
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/cost/summary", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("summary status = %d body=%s", rec.Code, rec.Body)
	}
	var b Breakdown
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("summary decode: %v", err)
	}
	if b.TotalMonthly <= 0 || len(b.PerResource) != 4 {
		t.Fatalf("summary breakdown = %+v", b)
	}

	// CSV export
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/cost/export?format=csv", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("csv status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/csv" {
		t.Fatalf("csv content-type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("csv content-disposition = %q", cd)
	}
	body := rec.Body.String()
	lines := strings.Split(strings.TrimSpace(body), "\n")
	if lines[0] != "provider,service,type,name,monthly_usd,notes" {
		t.Fatalf("csv header = %q", lines[0])
	}
	if len(lines) != 5 { // header + 4 resources
		t.Fatalf("csv lines = %d, want 5; body:\n%s", len(lines), body)
	}
	if !strings.Contains(body, "aws,s3,bucket,assets,0.1150") {
		t.Fatalf("csv missing s3 row:\n%s", body)
	}

	// JSON export
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/cost/export?format=json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("json export status = %d", rec.Code)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("json content-disposition = %q", cd)
	}

	// bad format
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/cost/export?format=xml", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad format status = %d, want 400", rec.Code)
	}
}
