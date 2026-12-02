package adminapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// testServer opens an in-memory store, applies core migrations, and mounts
// the full admin surface exactly as cmd/server does via MountAll.
func testServer(t *testing.T) (*httptest.Server, *db.Store) {
	t.Helper()
	st, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.ApplyMigrations(nil); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	root := http.NewServeMux()
	MountAll(root, Deps{Store: st})
	srv := httptest.NewServer(root)
	t.Cleanup(func() {
		srv.Close()
		st.Close()
	})
	return srv, st
}

func getJSON(t *testing.T, url string) map[string]any {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET %s: status %d: %s", url, resp.StatusCode, b)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("GET %s: decode: %v", url, err)
	}
	return out
}

func mustRegister(t *testing.T, st *db.Store, provider, service, typ, name string, attrs string) {
	t.Helper()
	if err := st.RegisterResource(db.Resource{
		Provider: provider, Service: service, Type: typ, Name: name, Attributes: attrs,
	}); err != nil {
		t.Fatalf("register %s/%s/%s/%s: %v", provider, service, typ, name, err)
	}
}

func TestHealthContract(t *testing.T) {
	srv, _ := testServer(t)
	out := getJSON(t, srv.URL+"/api/v1/health")
	if out["status"] != "ok" {
		t.Fatalf("status = %v", out["status"])
	}
	for _, k := range []string{"version", "docker_available", "uptime_s", "providers"} {
		if _, ok := out[k]; !ok {
			t.Fatalf("health missing key %q: %v", k, out)
		}
	}
	providers, _ := out["providers"].(map[string]any)
	for _, p := range []string{"aws", "azure", "gcp"} {
		if _, ok := providers[p]; !ok {
			t.Fatalf("health missing provider %q", p)
		}
	}
}

func TestResourcesListFilter(t *testing.T) {
	srv, st := testServer(t)
	mustRegister(t, st, "aws", "s3", "bucket", "photos", `{"acl":"private"}`)
	mustRegister(t, st, "aws", "sqs", "queue", "jobs", `{}`)
	mustRegister(t, st, "azure", "blob", "container", "PhotoStore", `{}`)

	all := getJSON(t, srv.URL+"/api/v1/resources")
	if n := len(all["resources"].([]any)); n != 3 {
		t.Fatalf("all resources = %d, want 3", n)
	}
	byProvider := getJSON(t, srv.URL+"/api/v1/resources?provider=aws")
	if n := len(byProvider["resources"].([]any)); n != 2 {
		t.Fatalf("provider=aws = %d, want 2", n)
	}
	byService := getJSON(t, srv.URL+"/api/v1/resources?provider=aws&service=sqs")
	if n := len(byService["resources"].([]any)); n != 1 {
		t.Fatalf("service=sqs = %d, want 1", n)
	}
	// q matches name substring, case-insensitive.
	byName := getJSON(t, srv.URL+"/api/v1/resources?q=PHOTO")
	if n := len(byName["resources"].([]any)); n != 2 {
		t.Fatalf("q=PHOTO = %d, want 2", n)
	}
	// q matches type substring.
	byType := getJSON(t, srv.URL+"/api/v1/resources?q=QUE")
	rs := byType["resources"].([]any)
	if len(rs) != 1 || rs[0].(map[string]any)["name"] != "jobs" {
		t.Fatalf("q=QUE = %v, want jobs queue", rs)
	}
}

func TestResourceDetailDecodesAttributes(t *testing.T) {
	srv, st := testServer(t)
	mustRegister(t, st, "aws", "s3", "bucket", "photos", `{"acl":"private","versioning":true}`)

	out := getJSON(t, srv.URL+"/api/v1/resources/aws%2Fs3%2Fbucket%2Fphotos")
	attrs, ok := out["attributes"].(map[string]any)
	if !ok {
		t.Fatalf("attributes not an object: %T %v", out["attributes"], out["attributes"])
	}
	if attrs["acl"] != "private" || attrs["versioning"] != true {
		t.Fatalf("attributes = %v", attrs)
	}
	if out["id"] != "aws/s3/bucket/photos" || out["type"] != "bucket" {
		t.Fatalf("detail = %v", out)
	}

	resp, err := http.Get(srv.URL + "/api/v1/resources/aws%2Fs3%2Fbucket%2Fmissing")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing detail status = %d", resp.StatusCode)
	}
}

func TestResourceDeleteGenericOnly(t *testing.T) {
	srv, st := testServer(t)
	mustRegister(t, st, "aws", "s3", "bucket", "gone", `{}`)
	if err := st.AddLink("aws/s3/bucket/gone", "aws/sqs/queue/q", "reads"); err != nil {
		t.Fatal(err)
	}

	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/v1/resources/aws%2Fs3%2Fbucket%2Fgone", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete status = %d", resp.StatusCode)
	}
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if out["deleted"] != "aws/s3/bucket/gone" {
		t.Fatalf("deleted = %v", out)
	}
	if out["note"] != "generic registry only" {
		t.Fatalf("note = %v, want generic-registry note", out)
	}
	if res, _ := st.GetResource("aws/s3/bucket/gone"); res != nil {
		t.Fatal("row still present after delete")
	}
	links, _ := st.ListLinks()
	if len(links) != 0 {
		t.Fatalf("links not cleaned: %v", links)
	}
	audits, _ := st.ListAudit(10, 0)
	if len(audits) == 0 || !strings.Contains(audits[0].Action, "DELETE /api/v1/resources/") {
		t.Fatalf("audit not written: %v", audits)
	}
}

func TestResourceDeleteWithDeleter(t *testing.T) {
	srv, st := testServer(t)
	mustRegister(t, st, "aws", "dynamodb", "table", "users", `{}`)

	var gotName string
	RegisterDeleter("aws", "dynamodb", func(name string) error {
		gotName = name
		return nil
	})
	defer RegisterDeleter("aws", "dynamodb", nil)

	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/v1/resources/aws%2Fdynamodb%2Ftable%2Fusers", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if gotName != "users" {
		t.Fatalf("deleter got name %q", gotName)
	}
	if _, hasNote := out["note"]; hasNote {
		t.Fatalf("unexpected note in %v", out)
	}

	// Failing deleter → 500 and the registry row stays.
	RegisterDeleter("aws", "dynamodb", func(name string) error { return fmt.Errorf("boom") })
	mustRegister(t, st, "aws", "dynamodb", "table", "stuck", `{}`)
	req, _ = http.NewRequest(http.MethodDelete, srv.URL+"/api/v1/resources/aws%2Fdynamodb%2Ftable%2Fstuck", nil)
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusInternalServerError {
		t.Fatalf("failing deleter status = %d", resp2.StatusCode)
	}
	if res, _ := st.GetResource("aws/dynamodb/table/stuck"); res == nil {
		t.Fatal("row removed despite deleter failure")
	}
}

func TestResourceDeleteWithInstanceScopedDeleter(t *testing.T) {
	st, err := db.Open(db.Config{SQLitePath: ":memory:"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.ApplyMigrations(nil); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	ctx := workspacectx.With(context.Background(), "team-a")
	resource := db.Resource{Provider: "aws", Service: "eks", Type: "cluster", Name: "dev", Attributes: `{}`}
	if err := st.RegisterResourceContext(ctx, resource); err != nil {
		t.Fatalf("register scoped resource: %v", err)
	}

	legacyCalled := false
	RegisterDeleter("aws", "eks", func(string) error {
		legacyCalled = true
		return fmt.Errorf("legacy deleter must not run")
	})
	defer RegisterDeleter("aws", "eks", nil)

	var gotWorkspace, gotType, gotName string
	d := Deps{Store: st, ResourceDeleters: map[string]ResourceDeleterFunc{
		"aws/eks": func(callCtx context.Context, typ, name string) error {
			gotWorkspace = workspacectx.From(callCtx)
			gotType = typ
			gotName = name
			return nil
		},
	}}
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/resources/aws/eks/cluster/dev", nil)
	req = req.WithContext(ctx)
	_, status, err := d.deleteResource(req, "aws/eks/cluster/dev")
	if err != nil || status != http.StatusOK {
		t.Fatalf("delete resource: status=%d err=%v", status, err)
	}
	if legacyCalled {
		t.Fatal("global compatibility deleter ran instead of the app-scoped deleter")
	}
	if gotWorkspace != "team-a" || gotType != "cluster" || gotName != "dev" {
		t.Fatalf("deleter args = workspace=%q type=%q name=%q", gotWorkspace, gotType, gotName)
	}
	if res, err := st.GetResourceContext(ctx, "aws/eks/cluster/dev"); err != nil || res != nil {
		t.Fatalf("registry row remains after scoped delete: res=%v err=%v", res, err)
	}
}

func TestResourceBulkDelete(t *testing.T) {
	srv, st := testServer(t)
	topicName := "projects/nimbus-project/topics/events"
	subscriptionName := "projects/nimbus-project/subscriptions/events-sub"
	topicID := "gcp/pubsub/topic/" + topicName
	subscriptionID := "gcp/pubsub/subscription/" + subscriptionName
	mustRegister(t, st, "gcp", "pubsub", "topic", topicName, `{}`)
	mustRegister(t, st, "gcp", "pubsub", "subscription", subscriptionName, `{}`)
	if err := st.AddLink(subscriptionID, topicID, "subscribes"); err != nil {
		t.Fatal(err)
	}

	var deletedNames []string
	RegisterDeleter("gcp", "pubsub", func(name string) error {
		deletedNames = append(deletedNames, name)
		return nil
	})
	defer RegisterDeleter("gcp", "pubsub", nil)

	body := fmt.Sprintf(`{"ids":[%q,%q,%q]}`, subscriptionID, topicID, topicID)
	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/v1/resources", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		payload, _ := io.ReadAll(resp.Body)
		t.Fatalf("bulk delete status = %d: %s", resp.StatusCode, payload)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out["requested"] != float64(2) {
		t.Fatalf("requested = %v, want 2 unique ids", out["requested"])
	}
	if deleted, _ := out["deleted"].([]any); len(deleted) != 2 {
		t.Fatalf("deleted = %v, want 2", out["deleted"])
	}
	if failed, _ := out["failed"].([]any); len(failed) != 0 {
		t.Fatalf("failed = %v, want none", failed)
	}
	if len(deletedNames) != 2 || deletedNames[0] != subscriptionName || deletedNames[1] != topicName {
		t.Fatalf("service deleter names = %v", deletedNames)
	}
	resources, _ := st.ListResources("gcp", "pubsub")
	if len(resources) != 0 {
		t.Fatalf("resources remain after bulk delete: %v", resources)
	}
	links, _ := st.ListLinks()
	if len(links) != 0 {
		t.Fatalf("links remain after bulk delete: %v", links)
	}
}

func TestResourceBulkDeleteReportsPartialFailures(t *testing.T) {
	srv, st := testServer(t)
	goodID := "aws/s3/bucket/good"
	stuckID := "aws/dynamodb/table/stuck"
	mustRegister(t, st, "aws", "s3", "bucket", "good", `{}`)
	mustRegister(t, st, "aws", "dynamodb", "table", "stuck", `{}`)
	RegisterDeleter("aws", "dynamodb", func(string) error { return fmt.Errorf("dependency still exists") })
	defer RegisterDeleter("aws", "dynamodb", nil)

	body := fmt.Sprintf(`{"ids":[%q,%q,%q,%q,%q]}`,
		goodID, goodID, stuckID, "aws/s3/bucket/missing", "invalid-id")
	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/v1/resources", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		payload, _ := io.ReadAll(resp.Body)
		t.Fatalf("bulk delete status = %d: %s", resp.StatusCode, payload)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out["requested"] != float64(4) {
		t.Fatalf("requested = %v, want 4 unique ids", out["requested"])
	}
	if deleted, _ := out["deleted"].([]any); len(deleted) != 1 || deleted[0] != goodID {
		t.Fatalf("deleted = %v, want only %s", out["deleted"], goodID)
	}
	if failed, _ := out["failed"].([]any); len(failed) != 3 {
		t.Fatalf("failed = %v, want 3 per-item failures", out["failed"])
	}
	if res, _ := st.GetResource(goodID); res != nil {
		t.Fatal("successful resource remains after bulk delete")
	}
	if res, _ := st.GetResource(stuckID); res == nil {
		t.Fatal("failed resource was removed")
	}
}

func TestResourceBulkDeleteRequiresExplicitIDs(t *testing.T) {
	srv, _ := testServer(t)
	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/v1/resources", strings.NewReader(`{"ids":[]}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty bulk delete status = %d, want 400", resp.StatusCode)
	}
}

func TestLinksEndpoint(t *testing.T) {
	srv, st := testServer(t)
	if err := st.AddLink("aws/sns/topic/alerts", "aws/sqs/queue/jobs", "subscribes"); err != nil {
		t.Fatal(err)
	}
	out := getJSON(t, srv.URL+"/api/v1/links")
	links := out["links"].([]any)
	if len(links) != 1 {
		t.Fatalf("links = %v", links)
	}
	l := links[0].(map[string]any)
	if l["from_id"] != "aws/sns/topic/alerts" || l["link_type"] != "subscribes" {
		t.Fatalf("link = %v", l)
	}
}

func TestAuditPagination(t *testing.T) {
	srv, st := testServer(t)
	for i := 0; i < 5; i++ {
		if err := st.WriteAudit(db.AuditEntry{Provider: "aws", Service: "s3", Action: fmt.Sprintf("PUT /b%d", i), Status: 200}); err != nil {
			t.Fatal(err)
		}
	}
	out := getJSON(t, srv.URL+"/api/v1/audit?limit=2&offset=1")
	entries := out["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	if out["limit"].(float64) != 2 || out["offset"].(float64) != 1 {
		t.Fatalf("paging echoed = %v", out)
	}
	// Limit is clamped to 1000.
	out = getJSON(t, srv.URL+"/api/v1/audit?limit=99999")
	if out["limit"].(float64) != 1000 {
		t.Fatalf("limit clamp = %v", out["limit"])
	}
}

func TestRequestsListAndClear(t *testing.T) {
	srv, st := testServer(t)
	st.WriteRequest(db.RequestEntry{Provider: "aws", Service: "s3", Method: "PUT", Path: "/b", Status: 200})
	st.WriteRequest(db.RequestEntry{Provider: "gcp", Service: "storage", Method: "GET", Path: "/storage/v1/b", Status: 200})

	out := getJSON(t, srv.URL+"/api/v1/requests")
	if n := len(out["requests"].([]any)); n != 2 {
		t.Fatalf("requests = %d, want 2", n)
	}
	out = getJSON(t, srv.URL+"/api/v1/requests?provider=gcp")
	rs := out["requests"].([]any)
	if len(rs) != 1 || rs[0].(map[string]any)["service"] != "storage" {
		t.Fatalf("provider filter = %v", rs)
	}

	req, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/v1/requests", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("clear status = %d", resp.StatusCode)
	}
	out = getJSON(t, srv.URL+"/api/v1/requests")
	if n := len(out["requests"].([]any)); n != 0 {
		t.Fatalf("requests after clear = %d", n)
	}
}

func TestRequestsStreamSSE(t *testing.T) {
	srv, st := testServer(t)

	resp, err := http.Get(srv.URL + "/api/v1/requests/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type = %q", ct)
	}

	// Emit a row after the stream is established; SSE should push it.
	go func() {
		time.Sleep(1500 * time.Millisecond)
		st.WriteRequest(db.RequestEntry{Provider: "aws", Service: "sqs", Method: "POST", Path: "/", Status: 200})
	}()

	reader := bufio.NewReader(resp.Body)
	deadline := time.Now().Add(4 * time.Second)
	var got strings.Builder
	for time.Now().Before(deadline) {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("stream read: %v", err)
		}
		got.WriteString(line)
		if strings.Contains(got.String(), `"service":"sqs"`) {
			break
		}
	}
	s := got.String()
	if !strings.Contains(s, "event: request") || !strings.Contains(s, `"service":"sqs"`) {
		t.Fatalf("stream payload = %q", s)
	}
}

func TestServicesCatalogAndToggle(t *testing.T) {
	srv, st := testServer(t)
	mustRegister(t, st, "aws", "s3", "bucket", "a", `{}`)
	mustRegister(t, st, "aws", "s3", "bucket", "b", `{}`)
	mustRegister(t, st, "azure", "network", "vnet", "hub", `{}`) // alias of catalog azure/vnet

	out := getJSON(t, srv.URL+"/api/v1/services")
	services := out["services"].([]any)
	if len(services) != 77 {
		t.Fatalf("catalog size = %d, want 77", len(services))
	}
	byKey := map[string]map[string]any{}
	for _, s := range services {
		m := s.(map[string]any)
		byKey[m["provider"].(string)+"/"+m["name"].(string)] = m
		if m["enabled"] != true {
			t.Fatalf("default enabled=false for %v", m)
		}
	}
	if byKey["aws/s3"]["resource_count"].(float64) != 2 {
		t.Fatalf("aws/s3 count = %v", byKey["aws/s3"])
	}
	if byKey["azure/vnet"]["resource_count"].(float64) != 1 {
		t.Fatalf("azure/vnet alias count = %v", byKey["azure/vnet"])
	}

	// Toggle off → on round-trip.
	toggle := func(provider, service string) map[string]any {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost,
			fmt.Sprintf("%s/api/v1/services/%s/%s/toggle", srv.URL, provider, service), nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		json.NewDecoder(resp.Body).Decode(&out)
		return out
	}
	off := toggle("aws", "sqs")
	if off["enabled"] != false {
		t.Fatalf("toggle off = %v", off)
	}
	if IsEnabled(st, "aws", "sqs") {
		t.Fatal("IsEnabled reports true after toggle off")
	}
	on := toggle("aws", "sqs")
	if on["enabled"] != true || !IsEnabled(st, "aws", "sqs") {
		t.Fatalf("toggle on = %v", on)
	}

	// Unknown service → 404.
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/services/aws/nope/toggle", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown toggle status = %d", resp.StatusCode)
	}
}

func TestEnsureAllServicesEnabled(t *testing.T) {
	_, st := testServer(t)

	// Simulate a service disabled by a previous run.
	_, err := st.DB().Exec(
		`INSERT INTO service_config(provider, service, enabled) VALUES ('aws', 'sqs', 0)`)
	if err != nil {
		t.Fatalf("seed disabled service: %v", err)
	}
	if IsEnabled(st, "aws", "sqs") {
		t.Fatal("sqs should be disabled before EnsureAllServicesEnabled")
	}

	if err := EnsureAllServicesEnabled(st); err != nil {
		t.Fatalf("EnsureAllServicesEnabled: %v", err)
	}

	for provider, services := range ServiceCatalog {
		for _, service := range services {
			if !IsEnabled(st, provider, service) {
				t.Fatalf("%s/%s is disabled after EnsureAllServicesEnabled", provider, service)
			}
		}
	}
}

func TestSettingsPutMerge(t *testing.T) {
	srv, _ := testServer(t)

	put := func(body string) map[string]any {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/v1/settings", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("PUT settings status %d: %s", resp.StatusCode, b)
		}
		var out map[string]any
		json.NewDecoder(resp.Body).Decode(&out)
		return out
	}
	put(`{"theme":"dark","refresh_ms":2000}`)
	merged := put(`{"refresh_ms":5000}`)["settings"].(map[string]any)
	if merged["theme"] != "dark" {
		t.Fatalf("merge lost theme: %v", merged)
	}
	if merged["refresh_ms"].(float64) != 5000 {
		t.Fatalf("merge did not overwrite refresh_ms: %v", merged)
	}
	out := getJSON(t, srv.URL+"/api/v1/settings")
	if out["settings"].(map[string]any)["theme"] != "dark" {
		t.Fatalf("GET settings = %v", out)
	}
}

func TestRegions(t *testing.T) {
	srv, _ := testServer(t)
	out := getJSON(t, srv.URL+"/api/v1/regions")
	regions := out["regions"].(map[string]any)
	defaults := out["default"].(map[string]any)
	for _, p := range []string{"aws", "azure", "gcp"} {
		list, ok := regions[p].([]any)
		if !ok || len(list) < 10 {
			t.Fatalf("regions[%s] = %v", p, regions[p])
		}
		if defaults[p] != list[0] {
			t.Fatalf("default[%s] = %v, want first entry %v", p, defaults[p], list[0])
		}
	}
	if defaults["aws"] != "us-east-1" {
		t.Fatalf("aws default = %v", defaults["aws"])
	}
}

func TestOpenAPIServed(t *testing.T) {
	srv, _ := testServer(t)
	resp, err := http.Get(srv.URL + "/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "application/yaml") {
		t.Fatalf("content-type = %q", ct)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != string(OpenAPIYAML) {
		t.Fatal("served document differs from embedded copy")
	}
	for _, p := range []string{
		"/api/v1/health", "/api/v1/resources", "/api/v1/resources/{id}",
		"/api/v1/auth/saml/login", "/api/v1/auth/saml/acs", "/api/v1/auth/saml/metadata",
		"/api/v1/identity/group-mappings", "/api/v1/identity/group-mappings/{id}",
		"/api/v1/scim/v2/ServiceProviderConfig", "/api/v1/scim/v2/Users", "/api/v1/scim/v2/Groups",
		"/api/v1/links", "/api/v1/audit", "/api/v1/requests", "/api/v1/requests/stream",
		"/api/v1/services", "/api/v1/services/{provider}/{service}/toggle",
		"/api/v1/settings", "/api/v1/regions",
		"/api/v1/chaos/scenarios", "/api/v1/chaos/scenarios/{id}", "/api/v1/chaos/scenarios/{id}/reset",
		"/api/v1/telemetry",
		"/api/v1/terraform/validate", "/api/v1/terraform/import", "/api/v1/terraform/export",
		"/api/v1/marketplace/modules", "/api/v1/marketplace/engines", "/api/v1/marketplace/modules/{namespace}/{name}/{provider}",
		"/api/v1/marketplace/custom-modules/resolve", "/api/v1/marketplace/validations",
		"/api/v1/marketplace/validations/local", "/api/v1/marketplace/validations/{id}",
		"/api/v1/cost/summary", "/api/v1/cost/export",
		"/api/v1/fidelity/captures", "/api/v1/fidelity/captures/import",
		"/api/v1/fidelity/captures/{id}/replay", "/api/v1/fidelity/replays/{id}/diffs",
		"/api/v1/fidelity/replays/{id}/promote", "/api/v1/fidelity/fixtures",
		"/api/v1/fidelity/fixtures/{id}", "/api/v1/fidelity/fixtures/{id}/export",
		"/api/v1/fidelity/replication/sources", "/api/v1/fidelity/replication/sources/{id}/inventory",
		"/api/v1/plugins", "/api/v1/events", "/api/v1/events/{id}",
		"/api/v1/webhooks", "/api/v1/webhooks/{id}", "/api/v1/webhook-deliveries",
		"/api/v1/webhook-deliveries/{id}/redeliver", "/api/v1/mocks",
		"/api/v1/mocks/{name}", "/mock/{name}/{path}",
	} {
		if !strings.Contains(string(body), "\n  "+p+":") {
			t.Fatalf("openapi.yaml missing path %s", p)
		}
	}
	for _, want := range []string{`operationId: "deleteResources"`, "BulkDeleteRequest:", "BulkDeleteResponse:"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("openapi.yaml missing bulk-delete contract %q", want)
		}
	}
	for _, want := range []string{`operationId: "validateTerraform"`, "TerraformValidationResult:", "TerraformImportLogEntry:"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("openapi.yaml missing Terraform validation contract %q", want)
		}
	}
	for _, want := range []string{`operationId: "createChaosScenario"`, `operationId: "resetChaosScenario"`, "ChaosScenarioStep:", "ChaosScenarioState:"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("openapi.yaml missing stateful scenario contract %q", want)
		}
	}
	for _, want := range []string{`operationId: "getProductTelemetryStatus"`, "ProductTelemetryPayload:", "ProductTelemetryStatus:"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("openapi.yaml missing product telemetry contract %q", want)
		}
	}
	for _, want := range []string{`operationId: "listMarketplaceModules"`, `operationId: "listMarketplaceEngines"`, `operationId: "resolveMarketplaceCustomModule"`, `operationId: "validateMarketplaceModule"`, `operationId: "validateLocalMarketplaceModule"`, "MarketplaceEngineCatalog:", "MarketplaceModuleDetail:", "MarketplaceValidationReport:"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("openapi.yaml missing Terraform Marketplace contract %q", want)
		}
	}
	for _, want := range []string{"saml_configured:", "scim_configured:", "GroupMapping:", "SCIMUser:", "SCIMGroup:"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("openapi.yaml missing enterprise identity contract %q", want)
		}
	}
	for _, want := range []string{"SanitizedPayload:", "FidelityCassette:", "FidelityCassetteCapture:", "FidelityReplayDiff:",
		"FidelityReplicationSourceInput:", "FidelityInventory:", "FidelityFixture:", "FidelityFixtureInput:", "authorization_configured:"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("openapi.yaml missing fidelity contract %q", want)
		}
	}
	for _, want := range []string{"PluginMetadata:", "Event:", "Webhook:", "WebhookDelivery:", "MockInput:", "MockSpec:",
		"team.events_webhooks", "team.openapi_mocks"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("openapi.yaml missing 1.0 extensibility contract %q", want)
		}
	}
	for _, want := range []string{"LicenseStatus:", "LicenseDenied:", `operationId: "getLicense"`} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("openapi.yaml missing licensing contract %q", want)
		}
	}
	if count := strings.Count(string(body), "CommercialLicenseRequired"); count < 8 {
		t.Fatalf("commercial HTTP 402 response is not referenced by mutation operations: count=%d", count)
	}
	// Structural sanity: top-level keys of an OpenAPI 3 document.
	for _, k := range []string{"openapi:", "info:", "paths:", "components:"} {
		if !strings.HasPrefix(string(body), "openapi:") && k == "openapi:" {
			t.Fatal("missing openapi key")
		}
		if !strings.Contains(string(body), "\n"+k) && k != "openapi:" {
			t.Fatalf("missing top-level key %s", k)
		}
	}
}

func TestOpenAPICanonicalDocument(t *testing.T) {
	root, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatalf("read canonical api/openapi.yaml: %v", err)
	}
	if string(root) != string(OpenAPIYAML) {
		t.Fatal("embedded OpenAPI document differs from api/openapi.yaml")
	}
}

func TestSwaggerServed(t *testing.T) {
	srv, _ := testServer(t)
	resp, err := http.Get(srv.URL + "/swagger")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	s := string(body)
	if resp.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("content-type = %q", resp.Header.Get("Content-Type"))
	}
	if strings.Contains(s, "cdn.") || strings.Contains(s, "https://unpkg") ||
		strings.Contains(s, `src="http`) || strings.Contains(s, `href="http`) {
		t.Fatal("swagger page references external assets (must be offline/self-contained)")
	}
	if !strings.Contains(s, "/openapi.yaml") {
		t.Fatal("swagger page does not fetch /openapi.yaml")
	}
}
