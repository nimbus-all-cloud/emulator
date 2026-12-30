package marketplace

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

func TestOfficialPublisherPolicy(t *testing.T) {
	tests := []struct {
		namespace, system, provider string
		allowed                     bool
	}{
		{"aws-ia", "aws", "aws", true},
		{"Azure", "azurerm", "azure", true},
		{"Azure", "azure", "azure", true},
		{"GoogleCloudPlatform", "google", "gcp", true},
		{"terraform-google-modules", "google", "gcp", true},
		{"terraform-aws-modules", "aws", "", false},
		{"datastax", "azure", "", false},
	}
	for _, test := range tests {
		provider, allowed := officialPublisher(test.namespace, test.system)
		if provider != test.provider || allowed != test.allowed {
			t.Errorf("officialPublisher(%q,%q) = %q,%v; want %q,%v", test.namespace, test.system, provider, allowed, test.provider, test.allowed)
		}
	}
}

func TestParseRegistryModuleURL(t *testing.T) {
	reference, err := ParseRegistryModuleURL("https://registry.terraform.io/modules/example/network/aws/latest")
	if err != nil {
		t.Fatal(err)
	}
	if reference.Namespace != "example" || reference.Name != "network" || reference.System != "aws" || reference.Version != "" {
		t.Fatalf("latest reference = %+v", reference)
	}
	reference, err = ParseRegistryModuleURL("https://registry.terraform.io/modules/example/network/google/1.2.3/")
	if err != nil || reference.Version != "1.2.3" {
		t.Fatalf("exact reference = %+v, err=%v", reference, err)
	}
	reference, err = ParseRegistryModuleURL("https://registry.terraform.io/modules/example/network/aws/latest?tab=inputs#usage")
	if err != nil || reference.Version != "" {
		t.Fatalf("browser link reference = %+v, err=%v", reference, err)
	}
	for _, rawURL := range []string{
		"http://registry.terraform.io/modules/example/network/aws/latest",
		"https://registry.terraform.io.evil.test/modules/example/network/aws/latest",
		"https://registry.terraform.io:443/modules/example/network/aws/latest",
		"https://user@registry.terraform.io/modules/example/network/aws/latest",
		"https://registry.terraform.io/modules/example/network/digitalocean/latest",
		"https://registry.terraform.io/providers/hashicorp/aws/latest",
	} {
		if _, err := ParseRegistryModuleURL(rawURL); !errors.Is(err, ErrInvalidAddress) {
			t.Errorf("ParseRegistryModuleURL(%q) error = %v, want ErrInvalidAddress", rawURL, err)
		}
	}
}

func TestRegistryRejectsUnknownProviderBeforeNetwork(t *testing.T) {
	client := NewRegistryClient(nil)
	client.baseURL = "http://127.0.0.1:1"
	_, err := client.List(context.Background(), "digitalocean", "", 20, 0)
	if !errors.Is(err, ErrInvalidAddress) {
		t.Fatalf("List error = %v, want ErrInvalidAddress", err)
	}
}

func TestRegistryClientRedirectsStayOnExactHTTPSRegistryHost(t *testing.T) {
	client := NewRegistryClient(nil)
	for _, endpoint := range []string{
		"http://registry.terraform.io/v1/modules/example/network/aws",
		"https://registry.terraform.io:443/v1/modules/example/network/aws",
		"https://registry.terraform.io.evil.test/v1/modules/example/network/aws",
	} {
		request, err := http.NewRequest(http.MethodGet, endpoint, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := client.httpClient.CheckRedirect(request, nil); err == nil {
			t.Errorf("redirect to %q was accepted", endpoint)
		}
	}
	request, _ := http.NewRequest(http.MethodGet, "https://registry.terraform.io/v1/modules/example/network/aws", nil)
	if err := client.httpClient.CheckRedirect(request, nil); err != nil {
		t.Fatalf("exact Registry redirect was rejected: %v", err)
	}
}

func TestRegistryListFiltersVerifiedPartnersOutsideAllowlist(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("verified") != "true" || r.URL.Query().Get("provider") != "aws" {
			t.Errorf("unexpected Registry query: %s", r.URL.RawQuery)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"meta": map[string]any{"limit": 100, "current_offset": 0},
			"modules": []map[string]any{
				{"namespace": "aws-ia", "name": "vpc", "provider": "aws", "version": "4.9.0", "verified": true, "downloads": 10},
				{"namespace": "datastax", "name": "partner", "provider": "aws", "version": "1.0.0", "verified": true, "downloads": 999},
				{"namespace": "aws-ia", "name": "unverified", "provider": "aws", "version": "1.0.0", "verified": false},
			},
		})
	}))
	defer server.Close()
	client := NewRegistryClient(slog.New(slog.NewTextHandler(io.Discard, nil)))
	client.baseURL = server.URL
	client.httpClient = server.Client()
	result, err := client.List(context.Background(), "aws", "vpc", 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 1 || len(result.Modules) != 1 || result.Modules[0].Address != "aws-ia/vpc/aws" {
		t.Fatalf("filtered catalog = %+v", result)
	}
	if !result.Modules[0].Official || !result.Modules[0].Verified {
		t.Fatalf("official flags = %+v", result.Modules[0])
	}
}

func TestRegistryDetailEnforcesPolicyBeforeNetwork(t *testing.T) {
	client := NewRegistryClient(nil)
	client.baseURL = "http://127.0.0.1:1"
	_, err := client.Detail(context.Background(), "datastax", "ai-stack", "azure", "1.0.0")
	if err != ErrNotOfficial {
		t.Fatalf("Detail error = %v, want ErrNotOfficial", err)
	}
}

func TestRegistryDetailFailsClosedOnMismatchedVersion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"namespace": "aws-ia", "name": "vpc", "provider": "aws",
			"version": "5.0.0", "verified": true,
		})
	}))
	defer server.Close()
	client := NewRegistryClient(slog.New(slog.NewTextHandler(io.Discard, nil)))
	client.baseURL = server.URL
	client.httpClient = server.Client()
	if _, err := client.Detail(context.Background(), "aws-ia", "vpc", "aws", "4.9.0"); err == nil {
		t.Fatal("Detail accepted a Registry response for a different version")
	}
}

func TestRegistryURLCanResolveUnverifiedModuleWithoutAddingItToCatalog(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"namespace": "example", "name": "network", "provider": "aws",
			"version": "1.2.3", "verified": false, "versions": []string{"1.0.0", "1.2.3"},
		})
	}))
	defer server.Close()
	client := NewRegistryClient(slog.New(slog.NewTextHandler(io.Discard, nil)))
	client.baseURL = server.URL
	client.httpClient = server.Client()
	detail, err := client.ResolveURL(context.Background(), "https://registry.terraform.io/modules/example/network/aws/1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Official || detail.Verified || detail.Provider != "aws" || detail.Version != "1.2.3" {
		t.Fatalf("custom detail = %+v", detail)
	}
	if detail.RegistryURL != "https://registry.terraform.io/modules/example/network/aws/1.2.3" {
		t.Fatalf("canonical Registry URL = %q", detail.RegistryURL)
	}
}

func TestRegistrySourceURLAllowsOnlyAbsoluteHTTPS(t *testing.T) {
	if got := safeSourceURL("https://github.com/aws-ia/terraform-aws-vpc"); got == "" {
		t.Fatal("safeSourceURL rejected an absolute HTTPS source")
	}
	for _, value := range []string{"javascript:alert(1)", "http://example.com/module", "//example.com/module", "https://user@example.com/module"} {
		if got := safeSourceURL(value); got != "" {
			t.Errorf("safeSourceURL(%q) = %q, want empty", value, got)
		}
	}
}

func TestRegistryListServesMarkedStaleCatalogAfterRefreshFailure(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls > 1 {
			http.Error(w, "temporary Registry outage", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"meta": map[string]any{"limit": 100, "current_offset": 0},
			"modules": []map[string]any{{
				"namespace": "aws-ia", "name": "vpc", "provider": "aws",
				"version": "4.9.0", "verified": true,
			}},
		})
	}))
	defer server.Close()
	client := NewRegistryClient(slog.New(slog.NewTextHandler(io.Discard, nil)))
	client.baseURL = server.URL
	client.httpClient = server.Client()
	client.cacheTTL = time.Nanosecond
	if first, err := client.List(context.Background(), "aws", "", 20, 0); err != nil || first.Stale {
		t.Fatalf("initial catalog = %+v, err=%v", first, err)
	}
	time.Sleep(time.Millisecond)
	stale, err := client.List(context.Background(), "aws", "", 20, 0)
	if err != nil || !stale.Stale || stale.Total != 1 || stale.Modules[0].Address != "aws-ia/vpc/aws" {
		t.Fatalf("stale catalog = %+v, err=%v", stale, err)
	}
}

func TestAnalyzeDeclaredCompatibilityAndCost(t *testing.T) {
	compatibility, prediction := analyzeDeclared([]ModuleResource{
		{Name: "assets", Type: "aws_s3_bucket"},
		{Name: "unsupported_box", Type: "aws_unsupported_custom_service"},
		{Name: "suffix", Type: "random_id"},
	})
	if compatibility.Total != 3 || compatibility.Supported != 1 || compatibility.Unsupported != 1 || compatibility.Local != 1 {
		t.Fatalf("compatibility = %+v", compatibility)
	}
	if compatibility.Percentage != 50 {
		t.Fatalf("percentage = %v, want 50", compatibility.Percentage)
	}
	if prediction.TotalMonthly <= 0 || len(prediction.PerResource) != 1 {
		t.Fatalf("prediction = %+v", prediction)
	}
}

func TestGeneratedWorkspaceUsesPinnedModuleAndJSONInputs(t *testing.T) {
	dir := t.TempDir()
	detail := ModuleDetail{ModuleSummary: ModuleSummary{
		Address: "aws-ia/vpc/aws", Namespace: "aws-ia", Name: "vpc", System: "aws", Version: "4.9.0",
	}}
	variables := map[string]any{"name": "demo", "az_count": float64(2)}
	if err := writeValidationWorkspace(dir, detail, variables); err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(filepath.Join(dir, "main.tf"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(config)
	for _, expected := range []string{`source  = "registry.terraform.io/aws-ia/vpc/aws"`, `version = "4.9.0"`, `name = var.module_inputs["name"]`} {
		if !strings.Contains(text, expected) {
			t.Errorf("main.tf missing %q:\n%s", expected, text)
		}
	}
	if strings.Contains(text, "demo") {
		t.Fatal("input value leaked into generated HCL")
	}
	info, _ := os.Stat(filepath.Join(dir, "terraform.tfvars.json"))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("tfvars mode = %o, want 600", info.Mode().Perm())
	}
}

func TestParsePlanRecursesAndCountsActions(t *testing.T) {
	raw := []byte(`{
      "planned_values":{"root_module":{"resources":[{"address":"random_id.x","mode":"managed","type":"random_id","name":"x","values":{}}],"child_modules":[{"resources":[{"address":"module.subject.aws_s3_bucket.assets","mode":"managed","type":"aws_s3_bucket","name":"assets","values":{"bucket":"demo"}},{"address":"module.subject.data.aws_caller_identity.current","mode":"data","type":"aws_caller_identity","name":"current","values":{}}]}]}},
      "resource_changes":[{"mode":"managed","change":{"actions":["create"]}},{"mode":"managed","change":{"actions":["delete","create"]}},{"mode":"data","change":{"actions":["read"]}}]
    }`)
	resources, summary, err := parsePlan(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(resources) != 2 || summary.Resources != 2 || summary.Add != 2 || summary.Destroy != 1 || summary.Read != 0 {
		t.Fatalf("resources=%+v summary=%+v", resources, summary)
	}
}

func TestCommandOutputRedactsInputsAndControlSequences(t *testing.T) {
	output := sanitizeCommandOutput(
		[]byte("\x1b[31msecret-token\x1b[0m nested value \"xy\"\x00"),
		map[string]any{"token": "secret-token", "nested": map[string]any{"code": "xy"}},
	)
	if strings.Contains(output, "secret-token") || strings.Contains(output, `"xy"`) || strings.Contains(output, "\x1b") || strings.Contains(output, "\x00") {
		t.Fatalf("unsafe output = %q", output)
	}
}

func TestRunnerCompletesPlanOnlyWorkflow(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "fake-tofu")
	script := `#!/bin/sh
if [ "$1" = "version" ]; then
  printf 'OpenTofu v1.12.6\n'
elif [ "$1" = "show" ]; then
  printf '%s' '{"planned_values":{"root_module":{"child_modules":[{"resources":[{"address":"module.subject.aws_s3_bucket.assets","mode":"managed","type":"aws_s3_bucket","name":"assets","values":{"bucket":"demo"}}]}]}},"resource_changes":[{"mode":"managed","change":{"actions":["create"]}}]}'
elif [ "$1" = "init" ]; then
  mkdir -p "$TF_DATA_DIR/modules/subject"
  printf 'resource "aws_s3_bucket" "assets" {}\n' > "$TF_DATA_DIR/modules/subject/main.tf"
  printf '{"Modules":[{"Key":"subject","Dir":"%s/modules/subject"}]}' "$TF_DATA_DIR" > "$TF_DATA_DIR/modules/modules.json"
  printf 'safe stage output'
else
  printf 'safe stage output'
fi
`
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	detail := ModuleDetail{
		ModuleSummary: ModuleSummary{Address: "aws-ia/test/aws", Namespace: "aws-ia", Name: "test", System: "aws", Version: "1.0.0", Official: true, Verified: true},
		Resources:     []ModuleResource{{Name: "assets", Type: "aws_s3_bucket"}},
	}
	runner := NewRunner(slog.New(slog.NewTextHandler(io.Discard, nil)))
	runner.lookPath = func(string) (string, error) { return binary, nil }
	// The fake engine is a shell script, which the bubblewrap sandbox cannot
	// run (no interpreter is bound); sandbox behavior has dedicated tests.
	runner.sandbox = nil
	injectTestIsolation(runner)
	report := runner.Validate(context.Background(), detail, map[string]any{"name": "sensitive-name"}, EngineOpenTofu)
	if report.Status != "passed" || report.Plan.Resources != 1 || report.Plan.Add != 1 {
		t.Fatalf("report = %+v", report)
	}
	if report.Sandbox != "none" {
		t.Fatalf("sandbox evidence = %q", report.Sandbox)
	}
	if report.Compatibility.Supported != 1 || report.Cost.TotalMonthly <= 0 || len(report.Stages) != 7 {
		t.Fatalf("analysis = compatibility=%+v cost=%+v stages=%+v", report.Compatibility, report.Cost, report.Stages)
	}
	if !strings.HasPrefix(report.ModuleDigest, "sha256:") || report.DigestAlgorithm != "sha256-tree-v1" {
		t.Fatalf("source integrity evidence = %+v", report)
	}
	if report.ExecutionEngine != EngineOpenTofu || report.ExecutionEngineVersion != "1.12.6" || report.Terraform != "fake-tofu" {
		t.Fatalf("execution engine evidence = %+v", report)
	}
	encoded, _ := json.Marshal(report)
	if strings.Contains(string(encoded), "sensitive-name") {
		t.Fatal("input value leaked into validation report")
	}

	detail.Official = false
	detail.Verified = false
	report = runner.Validate(context.Background(), detail, map[string]any{}, EngineOpenTofu)
	if report.Status != "passed" || len(report.Warnings) < 2 || !strings.Contains(strings.Join(report.Warnings, " "), "outside Nimbus") {
		t.Fatalf("custom module trust warnings = %+v", report.Warnings)
	}
}

func TestModuleSourceDigestIsDeterministicAndRejectsEscapes(t *testing.T) {
	workdir := t.TempDir()
	moduleDir := filepath.Join(workdir, ".terraform-data", "modules", "subject")
	if err := os.MkdirAll(filepath.Join(moduleDir, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(moduleDir, "main.tf"), []byte("module-content\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(moduleDir, "nested", "README.md"), []byte("docs\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := []byte(`{"Modules":[{"Key":"subject","Dir":".terraform-data/modules/subject"}]}`)
	if err := os.WriteFile(filepath.Join(workdir, ".terraform-data", "modules", "modules.json"), manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	first, err := moduleSourceDigest(workdir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(moduleDir, "main.tf"), 0o700); err != nil {
		t.Fatal(err)
	}
	second, err := moduleSourceDigest(workdir)
	if err != nil || first != second {
		t.Fatalf("digest changed with filesystem mode: first=%q second=%q err=%v", first, second, err)
	}
	if err := os.WriteFile(filepath.Join(moduleDir, "main.tf"), []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	third, err := moduleSourceDigest(workdir)
	if err != nil || third == first {
		t.Fatalf("digest did not change with content: first=%q third=%q err=%v", first, third, err)
	}
	outside := t.TempDir()
	escape := []byte(`{"Modules":[{"Key":"subject","Dir":"` + outside + `"}]}`)
	if err := os.WriteFile(filepath.Join(workdir, ".terraform-data", "modules", "modules.json"), escape, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := moduleSourceDigest(workdir); err == nil {
		t.Fatal("digest accepted a module directory outside the disposable workspace")
	}
}

func TestModuleTreeDigestRejectsSymlinkChainsThatEscape(t *testing.T) {
	root := t.TempDir()
	moduleDir := filepath.Join(root, "module")
	outside := filepath.Join(root, "outside")
	if err := os.MkdirAll(moduleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.tf"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The leaf target is lexically inside moduleDir, but its intermediate
	// directory symlink resolves outside. A lexical-only check misses this.
	if err := os.Symlink("../outside", filepath.Join(moduleDir, "nested")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nested/secret.tf", filepath.Join(moduleDir, "main.tf")); err != nil {
		t.Fatal(err)
	}
	if _, err := ModuleTreeDigest(moduleDir); err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("nested symlink escape was accepted: %v", err)
	}
}

func TestModuleTreeDigestAcceptsResolvableConfinedSymlink(t *testing.T) {
	moduleDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(moduleDir, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(moduleDir, "nested", "main.tf"), []byte("terraform {}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nested/main.tf", filepath.Join(moduleDir, "linked.tf")); err != nil {
		t.Fatal(err)
	}
	if _, err := ModuleTreeDigest(moduleDir); err != nil {
		t.Fatalf("confined symlink was rejected: %v", err)
	}
}

func TestValidationHistoryIsWorkspaceScopedAndRoundTripsEvidence(t *testing.T) {
	store, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	migrations := append(workspaces.Migrations(), Migrations()...)
	if err := store.ApplyMigrations(migrations); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB().Exec(`INSERT INTO workspaces(name,display_name,description,owner,created_at,updated_at) VALUES ('team-a','Team A','','','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	service := NewService(store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	service.historyRetention = time.Duration(1<<63 - 1)
	report := ValidationReport{
		ID: "mkt_history", Status: "passed", Module: ModuleSummary{Address: "aws-ia/vpc/aws", Version: "4.9.0"},
		ExecutionEngine: EngineOpenTofu, ExecutionEngineVersion: "1.12.6",
		ModuleDigest: "sha256:abc", DigestAlgorithm: "sha256-tree-v1",
		StartedAt: "2026-09-11T10:00:00Z", FinishedAt: "2026-09-11T10:00:01Z",
		Compatibility: Compatibility{Percentage: 100}, Plan: PlanSummary{Resources: 3},
		Cost: CostPrediction{TotalMonthly: 12.5}, Stages: []StageResult{}, Logs: []ValidationLog{}, Warnings: []string{},
	}
	teamContext := workspacectx.With(context.Background(), "team-a")
	if err := service.saveValidation(teamContext, report); err != nil {
		t.Fatal(err)
	}
	items, err := service.listValidationHistory(teamContext, report.Module.Address, 10)
	if err != nil || len(items) != 1 || items[0].ModuleDigest != report.ModuleDigest || items[0].PlannedResources != 3 {
		t.Fatalf("history = %+v, err=%v", items, err)
	}
	stored, err := service.getValidation(teamContext, report.ID)
	if err != nil || stored.ID != report.ID || stored.ModuleDigest != report.ModuleDigest {
		t.Fatalf("stored report = %+v, err=%v", stored, err)
	}
	defaultItems, err := service.listValidationHistory(context.Background(), "", 10)
	if err != nil || len(defaultItems) != 0 {
		t.Fatalf("default workspace history = %+v, err=%v", defaultItems, err)
	}
}

func TestMarketplaceHistoryRetentionIsValidatedAtStartup(t *testing.T) {
	for _, test := range []struct {
		value string
		want  time.Duration
		ok    bool
	}{
		{value: "", want: 90 * 24 * time.Hour, ok: true},
		{value: "24h", want: 24 * time.Hour, ok: true},
		{value: "720h", want: 30 * 24 * time.Hour, ok: true},
		{value: "23h59m", ok: false},
		{value: "forever", ok: false},
	} {
		retention, err := parseHistoryRetention(test.value)
		if test.ok && (err != nil || retention != test.want) {
			t.Fatalf("parseHistoryRetention(%q) = %s, %v; want %s", test.value, retention, err, test.want)
		}
		if !test.ok && err == nil {
			t.Fatalf("parseHistoryRetention(%q) accepted invalid value %s", test.value, retention)
		}
	}
}

func TestSignedOfflineCatalogAuthenticatesSourceAndSupportsPrivateModules(t *testing.T) {
	catalogDir := t.TempDir()
	sourceDir := filepath.Join(catalogDir, "modules", "network")
	if err := os.MkdirAll(sourceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "main.tf"), []byte(`resource "aws_s3_bucket" "assets" {}`), 0o600); err != nil {
		t.Fatal(err)
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	payload := CatalogPayload{
		Format: SignedCatalogFormat, CatalogID: "team-catalog", GeneratedAt: now.Format(time.RFC3339),
		ExpiresAt: now.Add(24 * time.Hour).Format(time.RFC3339),
		Modules: []CatalogModule{{
			SourceDir: "modules/network",
			Module: ModuleDetail{ModuleSummary: ModuleSummary{
				Address: "acme/network/aws", Namespace: "acme", Name: "network", System: "aws",
				Provider: "aws", Version: "1.2.3", Description: "Private network baseline",
			}, Resources: []ModuleResource{{Name: "assets", Type: "aws_s3_bucket"}}},
		}},
	}
	signed, err := SignCatalog(private, payload, catalogDir, now)
	if err != nil {
		t.Fatal(err)
	}
	catalogPath := filepath.Join(catalogDir, "catalog.json")
	if err := os.WriteFile(catalogPath, signed, 0o600); err != nil {
		t.Fatal(err)
	}
	document, err := LoadSignedCatalog(catalogPath, public, now)
	if err != nil || len(document.Payload.Modules) != 1 || !strings.HasPrefix(document.Payload.Modules[0].Digest, "sha256:") {
		t.Fatalf("signed catalog = %+v, err=%v", document, err)
	}
	t.Setenv("NIMBUS_MARKETPLACE_CATALOG_FILE", catalogPath)
	t.Setenv("NIMBUS_MARKETPLACE_CATALOG_PUBLIC_KEY", base64.StdEncoding.EncodeToString(public))
	t.Setenv("NIMBUS_MARKETPLACE_CATALOG_MODE", "offline")
	registry, err := registryFromEnv(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	list, err := registry.List(context.Background(), "aws", "private", 10, 0)
	if err != nil || len(list.Modules) != 1 || !list.Modules[0].CatalogTrusted || list.Modules[0].Official {
		t.Fatalf("offline list = %+v, err=%v", list, err)
	}
	detail, err := registry.Detail(context.Background(), "acme", "network", "aws", "1.2.3")
	if err != nil || !detail.CatalogTrusted || detail.LocalSource == "" || detail.ExpectedDigest == "" {
		t.Fatalf("offline detail = %+v, err=%v", detail, err)
	}
	workspace := t.TempDir()
	if err := writeValidationWorkspace(workspace, detail, map[string]any{}); err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(filepath.Join(workspace, "main.tf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(config), `source  = "./module-source"`) || strings.Contains(string(config), "\n  version =") {
		t.Fatalf("signed module wrapper is not local/pinned:\n%s", config)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "main.tf"), []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSignedCatalog(catalogPath, public, now); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("tampered source was accepted: %v", err)
	}
}

func TestSignedCatalogEnvironmentRejectsAmbiguousOrIncompleteConfiguration(t *testing.T) {
	for _, name := range []string{
		"NIMBUS_MARKETPLACE_CATALOG_FILE",
		"NIMBUS_MARKETPLACE_CATALOG_PUBLIC_KEY",
		"NIMBUS_MARKETPLACE_CATALOG_PUBLIC_KEY_FILE",
		"NIMBUS_MARKETPLACE_CATALOG_MODE",
	} {
		t.Setenv(name, "")
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := registryFromEnv(logger); err != nil {
		t.Fatalf("default live catalog rejected: %v", err)
	}

	for _, test := range []struct {
		name, file, inlineKey, keyFile, mode string
	}{
		{name: "offline without catalog", mode: "offline"},
		{name: "orphan inline key", inlineKey: "key"},
		{name: "orphan key file", keyFile: "/key"},
		{name: "both key sources", file: "/catalog", inlineKey: "key", keyFile: "/key"},
		{name: "unsupported mode", mode: "mirror"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("NIMBUS_MARKETPLACE_CATALOG_FILE", test.file)
			t.Setenv("NIMBUS_MARKETPLACE_CATALOG_PUBLIC_KEY", test.inlineKey)
			t.Setenv("NIMBUS_MARKETPLACE_CATALOG_PUBLIC_KEY_FILE", test.keyFile)
			t.Setenv("NIMBUS_MARKETPLACE_CATALOG_MODE", test.mode)
			if _, err := registryFromEnv(logger); err == nil {
				t.Fatal("incomplete/ambiguous signed catalog configuration was accepted")
			}
		})
	}
}

func TestSignedCatalogRejectsSignatureTampering(t *testing.T) {
	catalogDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(catalogDir, "module"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(catalogDir, "module", "main.tf"), []byte("terraform {}"), 0o600); err != nil {
		t.Fatal(err)
	}
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now().UTC().Truncate(time.Second)
	signed, err := SignCatalog(private, CatalogPayload{
		CatalogID: "private", ExpiresAt: now.Add(time.Hour).Format(time.RFC3339),
		Modules: []CatalogModule{{SourceDir: "module", Module: ModuleDetail{ModuleSummary: ModuleSummary{
			Namespace: "acme", Name: "sample", System: "google", Version: "1.0.0",
		}}}},
	}, catalogDir, now)
	if err != nil {
		t.Fatal(err)
	}
	var document SignedCatalog
	if err := json.Unmarshal(signed, &document); err != nil {
		t.Fatal(err)
	}
	document.Payload.Modules[0].Module.Description = "modified after signing"
	tampered, _ := json.Marshal(document)
	path := filepath.Join(catalogDir, "catalog.json")
	if err := os.WriteFile(path, tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSignedCatalog(path, public, now); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("tampered signature was accepted: %v", err)
	}
}

func TestRunnerQueueWaitUsesTheValidationTimeout(t *testing.T) {
	runner := &Runner{
		logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		timeout:       10 * time.Millisecond,
		lookPath:      func(string) (string, error) { return "/bin/true", nil },
		probeEngine:   func(context.Context, string) (string, string, error) { return EngineOpenTofu, "1.12.6", nil },
		defaultEngine: EngineOpenTofu,
		runGate:       make(chan struct{}, 1),
	}
	runner.runGate <- struct{}{}
	report := runner.Validate(context.Background(), ModuleDetail{ModuleSummary: ModuleSummary{
		Address: "aws-ia/test/aws", Namespace: "aws-ia", Name: "test",
		System: "aws", Version: "1.0.0", Official: true, Verified: true,
	}}, map[string]any{}, EngineOpenTofu)
	<-runner.runGate
	if report.Status != "failed" || len(report.Stages) != 2 || report.Stages[1].Name != "queue" {
		t.Fatalf("queue timeout report = %+v", report)
	}
}

type fakeRegistry struct {
	detail ModuleDetail
}

func (f fakeRegistry) List(context.Context, string, string, int, int) (CatalogResult, error) {
	return CatalogResult{Modules: []ModuleSummary{f.detail.ModuleSummary}, Total: 1, Limit: 24, Source: RegistryBaseURL}, nil
}

func (f fakeRegistry) Detail(context.Context, string, string, string, string) (ModuleDetail, error) {
	return f.detail, nil
}

func (f fakeRegistry) ResolveURL(context.Context, string) (ModuleDetail, error) {
	return f.detail, nil
}

type fakeValidator struct {
	called bool
	engine string
}

func (f *fakeValidator) Engines(context.Context) EngineCatalog {
	return EngineCatalog{Default: EngineOpenTofu, Engines: []EngineInfo{
		{ID: EngineOpenTofu, Name: "OpenTofu", Available: true, Version: "1.12.6", Default: true, Bundled: true},
		{ID: EngineTerraform, Name: "HashiCorp Terraform", Available: true, Version: "1.16.2", BringYourOwn: true},
	}}
}

func (f *fakeValidator) Validate(_ context.Context, detail ModuleDetail, variables map[string]any, engine string) ValidationReport {
	f.called = true
	f.engine = engine
	return ValidationReport{ID: "mkt_test", Status: "passed", Module: detail.ModuleSummary, ExecutionEngine: engine, ProvidedInputs: len(variables)}
}

func TestHTTPValidationChecksRequiredAndUnknownInputs(t *testing.T) {
	detail := ModuleDetail{
		ModuleSummary: ModuleSummary{Address: "aws-ia/vpc/aws", Namespace: "aws-ia", Name: "vpc", System: "aws", Version: "4.9.0", Official: true, Verified: true},
		Inputs:        []ModuleInput{{Name: "name", Type: "string", Required: true}},
	}
	validator := &fakeValidator{}
	service := &Service{registry: fakeRegistry{detail: detail}, validator: validator, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	mux := http.NewServeMux()
	RegisterRoutes(mux, service)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/marketplace/engines", nil)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"id":"opentofu"`) || !strings.Contains(recorder.Body.String(), `"id":"terraform"`) {
		t.Fatalf("engine catalog response = %d %s", recorder.Code, recorder.Body)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/v1/marketplace/validations", strings.NewReader(`{"namespace":"aws-ia","name":"vpc","provider":"aws","version":"4.9.0"}`))
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "missing") || validator.called {
		t.Fatalf("missing input response = %d %s called=%v", recorder.Code, recorder.Body, validator.called)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/v1/marketplace/validations", strings.NewReader(`{"namespace":"aws-ia","name":"vpc","provider":"aws","version":"4.9.0","variables":{"name":"demo","typo":true}}`))
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "unknown module input") {
		t.Fatalf("unknown input response = %d %s", recorder.Code, recorder.Body)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/v1/marketplace/validations", strings.NewReader(`{"namespace":"aws-ia","name":"vpc","provider":"aws","version":"4.9.0","engine":"terragrunt","variables":{"name":"demo"}}`))
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "opentofu") || validator.called {
		t.Fatalf("invalid engine response = %d %s called=%v", recorder.Code, recorder.Body, validator.called)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/v1/marketplace/validations", strings.NewReader(`{"namespace":"aws-ia","name":"vpc","provider":"aws","version":"4.9.0","engine":"terraform","variables":{"name":"demo"}}`))
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !validator.called || validator.engine != EngineTerraform || !strings.Contains(recorder.Body.String(), "mkt_test") {
		t.Fatalf("valid response = %d %s called=%v engine=%q", recorder.Code, recorder.Body, validator.called, validator.engine)
	}
}

func TestEngineIdentityDistinguishesOpenTofuFromTerraformCompatibilityAlias(t *testing.T) {
	dir := t.TempDir()
	tofu := filepath.Join(dir, "tofu")
	terra := filepath.Join(dir, "terraform-real")
	if err := os.WriteFile(tofu, []byte("#!/bin/sh\nprintf 'OpenTofu v1.12.6\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(terra, []byte("#!/bin/sh\nprintf 'Terraform v1.16.2\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NIMBUS_OPENTOFU_BIN", tofu)
	t.Setenv("NIMBUS_HASHICORP_TERRAFORM_BIN", terra)
	runner := NewRunner(slog.New(slog.NewTextHandler(io.Discard, nil)))
	catalog := runner.Engines(context.Background())
	if len(catalog.Engines) != 2 || !catalog.Engines[0].Available || catalog.Engines[0].Version != "1.12.6" || !catalog.Engines[1].Available || catalog.Engines[1].Version != "1.16.2" {
		t.Fatalf("engine catalog = %+v", catalog)
	}

	t.Setenv("NIMBUS_HASHICORP_TERRAFORM_BIN", tofu)
	runner = NewRunner(slog.New(slog.NewTextHandler(io.Discard, nil)))
	catalog = runner.Engines(context.Background())
	if !catalog.Engines[0].Available || catalog.Engines[1].Available || !strings.Contains(catalog.Engines[1].UnavailableWhy, "NIMBUS_HASHICORP_TERRAFORM_BIN") {
		t.Fatalf("compatibility alias should not be presented as Terraform: %+v", catalog)
	}
}

func TestInvalidDefaultEngineEnvFallsBackToTerraform(t *testing.T) {
	dir := t.TempDir()
	tofu := filepath.Join(dir, "tofu")
	terra := filepath.Join(dir, "terraform-real")
	if err := os.WriteFile(tofu, []byte("#!/bin/sh\nprintf 'OpenTofu v1.12.6\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(terra, []byte("#!/bin/sh\nprintf 'Terraform v1.16.2\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NIMBUS_OPENTOFU_BIN", tofu)
	t.Setenv("NIMBUS_HASHICORP_TERRAFORM_BIN", terra)
	t.Setenv("NIMBUS_MARKETPLACE_DEFAULT_ENGINE", "not-an-engine")

	runner := NewRunner(slog.New(slog.NewTextHandler(io.Discard, nil)))
	catalog := runner.Engines(context.Background())

	if catalog.Default != EngineTerraform {
		t.Fatalf("catalog default = %q, want terraform fallback for invalid env value", catalog.Default)
	}
	if !catalog.Engines[1].Default {
		t.Fatalf("terraform engine row = %+v, want default flag", catalog.Engines[1])
	}
}

func TestEngineCatalogDefaultFollowsMarketplaceDefaultEngineEnv(t *testing.T) {
	dir := t.TempDir()
	tofu := filepath.Join(dir, "tofu")
	terra := filepath.Join(dir, "terraform-real")
	if err := os.WriteFile(tofu, []byte("#!/bin/sh\nprintf 'OpenTofu v1.12.6\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(terra, []byte("#!/bin/sh\nprintf 'Terraform v1.16.2\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NIMBUS_OPENTOFU_BIN", tofu)
	t.Setenv("NIMBUS_HASHICORP_TERRAFORM_BIN", terra)
	t.Setenv("NIMBUS_MARKETPLACE_DEFAULT_ENGINE", "terraform")

	runner := NewRunner(slog.New(slog.NewTextHandler(io.Discard, nil)))
	catalog := runner.Engines(context.Background())

	if catalog.Default != EngineTerraform {
		t.Fatalf("catalog default = %q, want terraform", catalog.Default)
	}
	if catalog.Engines[1].ID != EngineTerraform || !catalog.Engines[1].Default {
		t.Fatalf("terraform engine row = %+v, want default flag", catalog.Engines[1])
	}
}

func TestEngineCandidatesPreserveLegacyOverrideBeforeProductFallback(t *testing.T) {
	t.Setenv("NIMBUS_OPENTOFU_BIN", "")
	t.Setenv("NIMBUS_HASHICORP_TERRAFORM_BIN", "")
	t.Setenv("NIMBUS_TERRAFORM_BIN", "/opt/legacy/terraform-compatible")
	if candidates := engineCandidates(EngineOpenTofu); len(candidates) != 2 || candidates[0] != "/opt/legacy/terraform-compatible" || candidates[1] != "tofu" {
		t.Fatalf("OpenTofu candidates = %v", candidates)
	}
	if candidates := engineCandidates(EngineTerraform); len(candidates) != 2 || candidates[0] != "/opt/legacy/terraform-compatible" || candidates[1] != "terraform" {
		t.Fatalf("Terraform candidates = %v", candidates)
	}
}

func TestHTTPCustomModuleRequiresExplicitUntrustedCodeAcknowledgement(t *testing.T) {
	detail := ModuleDetail{
		ModuleSummary: ModuleSummary{
			Address: "example/network/aws", RegistryURL: "https://registry.terraform.io/modules/example/network/aws/1.2.3",
			Namespace: "example", Name: "network", Provider: "aws", System: "aws", Version: "1.2.3",
		},
	}
	validator := &fakeValidator{}
	service := &Service{registry: fakeRegistry{detail: detail}, validator: validator, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	mux := http.NewServeMux()
	RegisterRoutes(mux, service)

	request := httptest.NewRequest(http.MethodPost, "/api/v1/marketplace/custom-modules/resolve", strings.NewReader(`{"registry_url":"https://registry.terraform.io/modules/example/network/aws/1.2.3"}`))
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "outside Nimbus") {
		t.Fatalf("custom resolve response = %d %s", recorder.Code, recorder.Body)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/v1/marketplace/validations", strings.NewReader(`{"registry_url":"https://registry.terraform.io/modules/example/network/aws/1.2.3","version":"1.2.3"}`))
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "acknowledgement") || validator.called {
		t.Fatalf("unacknowledged response = %d %s called=%v", recorder.Code, recorder.Body, validator.called)
	}

	request = httptest.NewRequest(http.MethodPost, "/api/v1/marketplace/validations", strings.NewReader(`{"registry_url":"https://registry.terraform.io/modules/example/network/aws/1.2.3","version":"1.2.3","acknowledge_untrusted_code":true}`))
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || !validator.called {
		t.Fatalf("acknowledged response = %d %s called=%v", recorder.Code, recorder.Body, validator.called)
	}
}

const localUploadModuleMain = `variable "name" {
  type = string
}

resource "aws_s3_bucket" "assets" {}
`

type localArchiveEntry struct {
	name     string
	body     string
	typeflag byte
	linkname string
}

func buildLocalModuleArchive(t *testing.T, entries []localArchiveEntry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	for _, entry := range entries {
		typeflag := entry.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}
		header := &tar.Header{Name: entry.name, Typeflag: typeflag, Mode: 0o600, Linkname: entry.linkname}
		if typeflag == tar.TypeReg || typeflag == tar.TypeRegA {
			header.Size = int64(len(entry.body))
		}
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Size > 0 {
			if _, err := tarWriter.Write([]byte(entry.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func localModuleUploadRequest(t *testing.T, archive []byte, fields map[string]string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if archive != nil {
		part, err := writer.CreateFormFile("module", "module.tar.gz")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(archive); err != nil {
			t.Fatal(err)
		}
	}
	for key, value := range fields {
		if err := writer.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/marketplace/validations/local", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

func localUploadService() (*Service, *fakeValidator) {
	validator := &fakeValidator{}
	return &Service{registry: fakeRegistry{}, validator: validator, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, validator
}

func TestHTTPLocalModuleUploadValidatesExtractedTree(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "fake-terraform")
	script := `#!/bin/sh
if [ "$1" = "version" ]; then
  printf 'Terraform v1.16.3\n'
elif [ "$1" = "show" ]; then
  printf '%s' '{"planned_values":{"root_module":{"child_modules":[{"resources":[{"address":"module.subject.aws_s3_bucket.assets","mode":"managed","type":"aws_s3_bucket","name":"assets","values":{"bucket":"demo"}}]}]}},"resource_changes":[{"mode":"managed","change":{"actions":["create"]}}]}'
elif [ "$1" = "init" ]; then
  mkdir -p "$TF_DATA_DIR/modules/subject"
  cat > "$TF_DATA_DIR/modules/subject/main.tf" <<'MODULEEOF'
variable "name" {
  type = string
}

resource "aws_s3_bucket" "assets" {}
MODULEEOF
  printf '{"Modules":[{"Key":"subject","Dir":"%s/modules/subject"}]}' "$TF_DATA_DIR" > "$TF_DATA_DIR/modules/modules.json"
  printf 'safe stage output'
else
  printf 'safe stage output'
fi
`
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	runner := NewRunner(slog.New(slog.NewTextHandler(io.Discard, nil)))
	runner.lookPath = func(string) (string, error) { return binary, nil }
	// The fake engine is a shell script, which the bubblewrap sandbox cannot
	// run (no interpreter is bound); sandbox behavior has dedicated tests.
	runner.sandbox = nil
	injectTestIsolation(runner)
	service := &Service{registry: fakeRegistry{}, validator: runner, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	mux := http.NewServeMux()
	RegisterRoutes(mux, service)

	archive := buildLocalModuleArchive(t, []localArchiveEntry{{name: "main.tf", body: localUploadModuleMain}})
	request := localModuleUploadRequest(t, archive, map[string]string{
		"provider":                   "aws",
		"acknowledge_untrusted_code": "true",
		"engine":                     "terraform",
		"variables":                  `{"name":"demo-upload"}`,
	})
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("local upload response = %d %s", recorder.Code, recorder.Body)
	}
	var response struct {
		Validation ValidationReport `json:"validation"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	report := response.Validation
	if report.Status != "passed" || report.Plan.Resources != 1 || report.Plan.Add != 1 {
		t.Fatalf("report = %+v", report)
	}
	if !strings.HasPrefix(report.ModuleDigest, "sha256:") || report.DigestAlgorithm != "sha256-tree-v1" {
		t.Fatalf("source integrity evidence = %+v", report)
	}
	if report.Module.Address != "local/local-module/aws" || report.Module.Version != localModuleVersion {
		t.Fatalf("local module identity = %+v", report.Module)
	}
	if report.ExecutionEngine != EngineTerraform || report.ExecutionEngineVersion != "1.16.3" {
		t.Fatalf("execution engine evidence = %+v", report)
	}
	if encoded, _ := json.Marshal(report); strings.Contains(string(encoded), "demo-upload") {
		t.Fatal("input value leaked into validation report")
	}
}

func TestHTTPLocalModuleUploadRejectsUnsafeArchivesAndBadFields(t *testing.T) {
	service, validator := localUploadService()
	mux := http.NewServeMux()
	RegisterRoutes(mux, service)
	validFields := map[string]string{"provider": "aws", "acknowledge_untrusted_code": "true"}
	validArchive := func() []byte {
		return buildLocalModuleArchive(t, []localArchiveEntry{{name: "main.tf", body: localUploadModuleMain}})
	}
	post := func(archive []byte, fields map[string]string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, localModuleUploadRequest(t, archive, fields))
		return recorder
	}

	escaping := buildLocalModuleArchive(t, []localArchiveEntry{{name: "../evil.tf", body: "resource \"null_resource\" \"x\" {}\n"}})
	if recorder := post(escaping, validFields); recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "escapes") {
		t.Fatalf("path escape response = %d %s", recorder.Code, recorder.Body)
	}

	linked := buildLocalModuleArchive(t, []localArchiveEntry{
		{name: "main.tf", body: localUploadModuleMain},
		{name: "linked.tf", typeflag: tar.TypeSymlink, linkname: "main.tf"},
	})
	if recorder := post(linked, validFields); recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "not a regular file") {
		t.Fatalf("symlink response = %d %s", recorder.Code, recorder.Body)
	}

	oversized := buildLocalModuleArchive(t, []localArchiveEntry{{name: "main.tf", body: strings.Repeat("#", localUploadMaxFileBytes+1)}})
	if recorder := post(oversized, validFields); recorder.Code != http.StatusRequestEntityTooLarge || !strings.Contains(recorder.Body.String(), "per-file") {
		t.Fatalf("oversize response = %d %s", recorder.Code, recorder.Body)
	}

	unacknowledged := map[string]string{"provider": "aws"}
	if recorder := post(validArchive(), unacknowledged); recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), `"required_field":"acknowledge_untrusted_code"`) {
		t.Fatalf("unacknowledged response = %d %s", recorder.Code, recorder.Body)
	}

	wrongProvider := map[string]string{"provider": "digitalocean", "acknowledge_untrusted_code": "true"}
	if recorder := post(validArchive(), wrongProvider); recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "provider") {
		t.Fatalf("provider response = %d %s", recorder.Code, recorder.Body)
	}

	unknownField := map[string]string{"provider": "aws", "acknowledge_untrusted_code": "true", "surprise": "x"}
	if recorder := post(validArchive(), unknownField); recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "unknown form field") {
		t.Fatalf("unknown field response = %d %s", recorder.Code, recorder.Body)
	}

	badEngine := map[string]string{"provider": "aws", "acknowledge_untrusted_code": "true", "engine": "terragrunt"}
	if recorder := post(validArchive(), badEngine); recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "opentofu") {
		t.Fatalf("engine response = %d %s", recorder.Code, recorder.Body)
	}

	if validator.called {
		t.Fatal("validator ran for a rejected upload")
	}
}
