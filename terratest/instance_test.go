package nimbustest_test

import (
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	nimbustest "github.com/nimbus-all-cloud/emulator/terratest"
)

// --- raw HTTP helpers -------------------------------------------------------

func doReq(t *testing.T, method, url string, body io.Reader, contentType string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatalf("build request %s %s: %v", method, url, err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	// SigV4-shaped Authorization header (never validated, SPEC §3.4) so the
	// gateway resolves the AWS service from the credential scope exactly the
	// way real SDK/CLI calls are routed.
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential=nimbus/20240101/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=deadbeef")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s %s response: %v", method, url, err)
	}
	return resp.StatusCode, data
}

// createBucket creates an S3 bucket via raw REST-XML (PUT /aws/{bucket}).
func createBucket(t *testing.T, inst *nimbustest.Instance, name string) {
	t.Helper()
	status, body := doReq(t, http.MethodPut, inst.AWSEndpoint()+name, nil, "")
	if status != http.StatusOK {
		t.Fatalf("CreateBucket %s: status %d: %s", name, status, body)
	}
}

// listBuckets returns the raw ListBuckets XML body.
func listBuckets(t *testing.T, inst *nimbustest.Instance) string {
	t.Helper()
	status, body := doReq(t, http.MethodGet, inst.AWSEndpoint(), nil, "")
	if status != http.StatusOK {
		t.Fatalf("ListBuckets: status %d: %s", status, body)
	}
	return string(body)
}

// sqsQuery issues an SQS query-protocol call and returns the XML body.
func sqsQuery(t *testing.T, inst *nimbustest.Instance, form url.Values) string {
	t.Helper()
	status, body := doReq(t, http.MethodPost, inst.AWSEndpoint(),
		strings.NewReader(form.Encode()),
		"application/x-www-form-urlencoded")
	if status != http.StatusOK {
		t.Fatalf("SQS %s: status %d: %s", form.Get("Action"), status, body)
	}
	return string(body)
}

// --- tests ------------------------------------------------------------------

func TestBootHealthAndEndpoints(t *testing.T) {
	inst := nimbustest.New(t)

	status, body := doReq(t, http.MethodGet, inst.Endpoint()+"/api/v1/health", nil, "")
	if status != http.StatusOK {
		t.Fatalf("health: status %d: %s", status, body)
	}
	if !strings.Contains(string(body), `"status"`) {
		t.Fatalf("health body missing status: %s", body)
	}

	if !strings.HasPrefix(inst.Endpoint(), "http://127.0.0.1:") {
		t.Fatalf("unexpected endpoint %q", inst.Endpoint())
	}
	if got, want := inst.AWSEndpoint(), inst.Endpoint()+"/aws/"; got != want {
		t.Fatalf("AWSEndpoint = %q, want %q", got, want)
	}
	if got, want := inst.AzureEndpoint(), inst.Endpoint()+"/azure/"; got != want {
		t.Fatalf("AzureEndpoint = %q, want %q", got, want)
	}
	if got, want := inst.GCPEndpoint(), inst.Endpoint()+"/gcp/"; got != want {
		t.Fatalf("GCPEndpoint = %q, want %q", got, want)
	}
	if inst.Region() != "us-east-1" {
		t.Fatalf("default region = %q", inst.Region())
	}
	if _, err := os.Stat(filepath.Join(inst.StateDir(), "nimbus.db")); err != nil {
		t.Fatalf("sqlite file missing in StateDir: %v", err)
	}

	// Custom region.
	inst2 := nimbustest.New(t, nimbustest.WithRegion("eu-west-1"))
	if inst2.Region() != "eu-west-1" {
		t.Fatalf("WithRegion: got %q", inst2.Region())
	}
	if inst2.Env()["AWS_REGION"] != "eu-west-1" {
		t.Fatalf("WithRegion env: got %q", inst2.Env()["AWS_REGION"])
	}
}

// TestRawHTTPBootSample proves the emulated endpoints work end to end with
// raw HTTP: create an S3 bucket and an SQS queue against a live instance.
func TestRawHTTPBootSample(t *testing.T) {
	inst := nimbustest.New(t)

	createBucket(t, inst, "sample-bucket")
	if xmlBody := listBuckets(t, inst); !strings.Contains(xmlBody, "<Name>sample-bucket</Name>") {
		t.Fatalf("ListBuckets missing sample-bucket: %s", xmlBody)
	}

	created := sqsQuery(t, inst, url.Values{
		"Action":    {"CreateQueue"},
		"QueueName": {"sample-queue"},
	})
	if !strings.Contains(created, "sample-queue") {
		t.Fatalf("CreateQueue response missing queue: %s", created)
	}
	listed := sqsQuery(t, inst, url.Values{"Action": {"ListQueues"}})
	if !strings.Contains(listed, "sample-queue") {
		t.Fatalf("ListQueues missing sample-queue: %s", listed)
	}
}

func TestInstanceIsolation(t *testing.T) {
	a := nimbustest.New(t)
	b := nimbustest.New(t)

	if a.Endpoint() == b.Endpoint() {
		t.Fatalf("instances share endpoint %s", a.Endpoint())
	}
	if a.StateDir() == b.StateDir() {
		t.Fatalf("instances share state dir %s", a.StateDir())
	}

	createBucket(t, a, "only-in-a")
	if !strings.Contains(listBuckets(t, a), "only-in-a") {
		t.Fatalf("bucket missing in owning instance")
	}
	if strings.Contains(listBuckets(t, b), "only-in-a") {
		t.Fatalf("bucket leaked into second instance")
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	inst := nimbustest.New(t)

	createBucket(t, inst, "snap-a")
	snap := inst.Snapshot(t)
	if len(snap) == 0 {
		t.Fatalf("empty snapshot")
	}

	createBucket(t, inst, "snap-b")
	listed := listBuckets(t, inst)
	if !strings.Contains(listed, "snap-a") || !strings.Contains(listed, "snap-b") {
		t.Fatalf("expected both buckets before restore: %s", listed)
	}

	inst.Restore(t, snap)
	listed = listBuckets(t, inst)
	if !strings.Contains(listed, "snap-a") {
		t.Fatalf("snap-a missing after restore: %s", listed)
	}
	if strings.Contains(listed, "snap-b") {
		t.Fatalf("snap-b should be gone after restore: %s", listed)
	}
}

const fixtureState = `{
  "version": 4,
  "terraform_version": "1.6.0",
  "serial": 1,
  "lineage": "11111111-2222-3333-4444-555555555555",
  "outputs": {},
  "resources": [
    {
      "mode": "managed",
      "type": "aws_s3_bucket",
      "name": "fixtures",
      "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
      "instances": [
        {"schema_version": 0, "attributes": {"bucket": "fixture-bucket", "region": "us-east-1"}}
      ]
    },
    {
      "mode": "managed",
      "type": "aws_sqs_queue",
      "name": "jobs",
      "provider": "provider[\"registry.terraform.io/hashicorp/aws\"]",
      "instances": [
        {"schema_version": 0, "attributes": {"name": "fixture-queue"}}
      ]
    }
  ]
}`

func TestFixtureSeeding(t *testing.T) {
	// Stream fixture.
	inst := nimbustest.New(t, nimbustest.WithFixture(strings.NewReader(fixtureState)))
	if xmlBody := listBuckets(t, inst); !strings.Contains(xmlBody, "<Name>fixture-bucket</Name>") {
		t.Fatalf("seeded bucket not listable: %s", xmlBody)
	}
	if body := sqsQuery(t, inst, url.Values{"Action": {"ListQueues"}}); !strings.Contains(body, "fixture-queue") {
		t.Fatalf("seeded queue not listable: %s", body)
	}

	// File fixture.
	fixturePath := filepath.Join(t.TempDir(), "fixture.tfstate")
	if err := os.WriteFile(fixturePath, []byte(fixtureState), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	inst2 := nimbustest.New(t, nimbustest.WithFixtureFile(fixturePath))
	if xmlBody := listBuckets(t, inst2); !strings.Contains(xmlBody, "<Name>fixture-bucket</Name>") {
		t.Fatalf("file-seeded bucket not listable: %s", xmlBody)
	}
}

func TestRequestsInspector(t *testing.T) {
	inst := nimbustest.New(t)
	createBucket(t, inst, "inspected-bucket")

	recs := inst.Requests(t)
	if len(recs) == 0 {
		t.Fatalf("request log empty after CreateBucket")
	}
	found := false
	for _, r := range recs {
		if r.Method == http.MethodPut && r.Provider == "aws" && r.Service == "s3" &&
			strings.Contains(r.Path, "inspected-bucket") && r.Status == http.StatusOK {
			found = true
			if r.At.IsZero() {
				t.Fatalf("request record has zero timestamp: %+v", r)
			}
		}
	}
	if !found {
		t.Fatalf("CreateBucket not found in request log: %+v", recs)
	}
}

// junitDoc mirrors the report structure for validation.
type junitDoc struct {
	XMLName  xml.Name `xml:"testsuite"`
	Name     string   `xml:"name,attr"`
	Tests    int      `xml:"tests,attr"`
	Failures int      `xml:"failures,attr"`
	Cases    []struct {
		Name      string `xml:"name,attr"`
		Classname string `xml:"classname,attr"`
		Time      string `xml:"time,attr"`
		Failure   *struct {
			Message string `xml:"message,attr"`
		} `xml:"failure"`
	} `xml:"testcase"`
	SystemOut string `xml:"system-out"`
}

func parseJUnit(t *testing.T, path string) junitDoc {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read junit %s: %v", path, err)
	}
	if !strings.HasPrefix(string(data), `<?xml version="1.0"`) {
		t.Fatalf("junit missing XML header: %.80s", data)
	}
	var doc junitDoc
	if err := xml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("junit not well-formed XML: %v\n%s", err, data)
	}
	return doc
}

func TestJUnitReport(t *testing.T) {
	inst := nimbustest.New(t)
	createBucket(t, inst, "junit-bucket") // ensure request log non-empty

	inst.RecordResult("apply-cluster", 120*time.Millisecond, nil)
	inst.RecordResult("verify-cluster", 80*time.Millisecond, errors.New("cluster not ready"))

	path := filepath.Join(t.TempDir(), "reports", "junit.xml") // nested dir: created on demand
	inst.WriteJUnit(t, path)

	doc := parseJUnit(t, path)
	if !strings.HasPrefix(doc.Name, "nimbus-") {
		t.Fatalf("testsuite name = %q", doc.Name)
	}
	if doc.Tests != 2 || doc.Failures != 1 {
		t.Fatalf("counts: tests=%d failures=%d, want 2/1", doc.Tests, doc.Failures)
	}
	if len(doc.Cases) != 2 {
		t.Fatalf("testcases = %d, want 2", len(doc.Cases))
	}
	if doc.Cases[0].Name != "apply-cluster" || doc.Cases[0].Failure != nil {
		t.Fatalf("case 0 wrong: %+v", doc.Cases[0])
	}
	if doc.Cases[1].Name != "verify-cluster" || doc.Cases[1].Failure == nil ||
		doc.Cases[1].Failure.Message != "cluster not ready" {
		t.Fatalf("case 1 wrong: %+v", doc.Cases[1])
	}
	for _, c := range doc.Cases {
		if c.Classname != doc.Name || c.Time == "" {
			t.Fatalf("case missing classname/time: %+v", c)
		}
	}
	if !strings.Contains(doc.SystemOut, "junit-bucket") {
		t.Fatalf("system-out missing request log summary: %q", doc.SystemOut)
	}
}

func TestJUnitAutoWriteOnCleanup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auto.xml")

	// The subtest's cleanup records its own result and writes the report.
	t.Run("inner", func(t *testing.T) {
		nimbustest.New(t, nimbustest.WithJUnit(path))
	})

	doc := parseJUnit(t, path)
	if doc.Tests != 1 || doc.Failures != 0 {
		t.Fatalf("counts: tests=%d failures=%d, want 1/0", doc.Tests, doc.Failures)
	}
	if doc.Cases[0].Name != "TestJUnitAutoWriteOnCleanup/inner" {
		t.Fatalf("auto-recorded case name = %q", doc.Cases[0].Name)
	}
}

func TestEnvAndSetEnv(t *testing.T) {
	inst := nimbustest.New(t)

	env := inst.Env()
	want := map[string]string{
		"NIMBUS_ENDPOINT":       inst.Endpoint(),
		"AWS_ENDPOINT_URL":      inst.AWSEndpoint(),
		"AWS_REGION":            "us-east-1",
		"AWS_ACCESS_KEY_ID":     "nimbus",
		"AWS_SECRET_ACCESS_KEY": "nimbus",
		"AZURE_ENDPOINT":        inst.AzureEndpoint(),
		"GCP_ENDPOINT":          inst.GCPEndpoint(),
	}
	if len(env) != len(want) {
		t.Fatalf("Env() has %d entries, want %d: %v", len(env), len(want), env)
	}
	for k, v := range want {
		if env[k] != v {
			t.Fatalf("Env()[%s] = %q, want %q", k, env[k], v)
		}
	}

	inst.SetEnv(t)
	for k, v := range want {
		if os.Getenv(k) != v {
			t.Fatalf("after SetEnv: %s = %q, want %q", k, os.Getenv(k), v)
		}
	}
}

func TestKeepState(t *testing.T) {
	var stateDir string
	t.Run("inner", func(t *testing.T) {
		inst := nimbustest.New(t, nimbustest.WithKeepState())
		stateDir = inst.StateDir()
	})
	if stateDir == "" {
		t.Fatalf("state dir not captured")
	}
	if _, err := os.Stat(filepath.Join(stateDir, "nimbus.db")); err != nil {
		t.Fatalf("WithKeepState: db file should survive cleanup: %v", err)
	}
	os.RemoveAll(stateDir)
}
