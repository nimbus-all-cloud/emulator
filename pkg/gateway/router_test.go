package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nimbus-all-cloud/emulator/pkg/cloudctx"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

type fakeService struct {
	provider string
	name     string
	patterns map[string]http.HandlerFunc
}

func TestRouterSelectsRegionAndPartition(t *testing.T) {
	router := NewRouter(testDeps(t))
	router.RegisterHTTP(fakeService{"aws", "dynamodb", map[string]http.HandlerFunc{"/": func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, cloudctx.Region(r.Context(), "missing")+"/"+cloudctx.Partition(r.Context(), "missing"))
	}}})
	recorder := do(router, http.MethodPost, "/aws/", "", map[string]string{
		"X-Amz-Target":  "DynamoDB_20120810.ListTables",
		"Authorization": "AWS4-HMAC-SHA256 Credential=AKID/20260827/us-gov-west-1/dynamodb/aws4_request, SignedHeaders=host, Signature=00",
	}, "")
	if recorder.Code != http.StatusOK || recorder.Body.String() != "us-gov-west-1/aws-us-gov" {
		t.Fatalf("SigV4 location response = %d %q", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get(cloudctx.RegionHeader) != "us-gov-west-1" || recorder.Header().Get(cloudctx.PartitionHeader) != "aws-us-gov" {
		t.Fatalf("location headers = %#v", recorder.Header())
	}

	recorder = do(router, http.MethodPost, "/aws/", "", map[string]string{
		"X-Amz-Target": "DynamoDB_20120810.ListTables", cloudctx.RegionHeader: "../bad",
	}, "")
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "invalid X-Nimbus-Region") {
		t.Fatalf("invalid region response = %d %q", recorder.Code, recorder.Body.String())
	}
}

func (f fakeService) Provider() string           { return f.provider }
func (f fakeService) Name() string               { return f.name }
func (f fakeService) Migrations() []db.Migration { return nil }
func (f fakeService) RegisterHTTP(mux *http.ServeMux) {
	for pattern, h := range f.patterns {
		mux.HandleFunc(pattern, h)
	}
}

func okHandler(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, body)
	}
}

func testDeps(t *testing.T) Deps {
	t.Helper()
	store, err := db.Open(db.Config{SQLitePath: filepath.Join(t.TempDir(), "gw-test.db")})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.ApplyMigrations(nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return Deps{Store: store, Config: Config{Port: "0", DefaultRegion: "us-east-1"}}
}

func newAWSRouter(t *testing.T) *Router {
	t.Helper()
	r := NewRouter(testDeps(t))
	// Query/JSON-protocol services accept any method at "/" (root catch-all).
	r.RegisterHTTP(fakeService{"aws", "sqs", map[string]http.HandlerFunc{"/": okHandler(`{"svc":"sqs"}`)}})
	r.RegisterHTTP(fakeService{"aws", "sns", map[string]http.HandlerFunc{"/": okHandler(`{"svc":"sns"}`)}})
	r.RegisterHTTP(fakeService{"aws", "dynamodb", map[string]http.HandlerFunc{"/": okHandler(`{"svc":"dynamodb"}`)}})
	r.RegisterHTTP(fakeService{"aws", "ecs", map[string]http.HandlerFunc{"/": okHandler(`{"svc":"ecs"}`)}})
	r.RegisterHTTP(fakeService{"aws", "eks", map[string]http.HandlerFunc{"POST /clusters": okHandler(`{"svc":"eks"}`)}})
	r.RegisterHTTP(fakeService{"aws", "wafv2", map[string]http.HandlerFunc{"/": okHandler(`{"svc":"wafv2"}`)}})
	r.RegisterHTTP(fakeService{"aws", "ecr", map[string]http.HandlerFunc{"/": okHandler(`{"svc":"ecr"}`)}})
	r.RegisterHTTP(fakeService{"aws", "kms", map[string]http.HandlerFunc{"/": okHandler(`{"svc":"kms"}`)}})
	r.RegisterHTTP(fakeService{"aws", "ssm", map[string]http.HandlerFunc{"/": okHandler(`{"svc":"ssm"}`)}})
	r.RegisterHTTP(fakeService{"aws", "events", map[string]http.HandlerFunc{"/": okHandler(`{"svc":"events"}`)}})
	r.RegisterHTTP(fakeService{"aws", "kinesis", map[string]http.HandlerFunc{"/": okHandler(`{"svc":"kinesis"}`)}})
	r.RegisterHTTP(fakeService{"aws", "cloudwatch", map[string]http.HandlerFunc{"/": okHandler(`{"svc":"cloudwatch"}`)}})
	r.RegisterHTTP(fakeService{"aws", "stepfunctions", map[string]http.HandlerFunc{"/": okHandler(`{"svc":"stepfunctions"}`)}})
	r.RegisterHTTP(fakeService{"aws", "lambda", map[string]http.HandlerFunc{"POST /2015-03-31/functions": okHandler(`{"svc":"lambda"}`)}})
	// s3 registered last: broad catch-all patterns.
	r.RegisterHTTP(fakeService{"aws", "s3", map[string]http.HandlerFunc{
		"GET /{bucket}":          okHandler(`{"svc":"s3"}`),
		"GET /{bucket}/{key...}": okHandler(`{"svc":"s3"}`),
	}})
	r.RegisterHTTP(fakeService{"azure", "blob", map[string]http.HandlerFunc{"PUT /{container}": okHandler(`{"svc":"blob"}`)}})
	r.RegisterHTTP(fakeService{"gcp", "gcs", map[string]http.HandlerFunc{"POST /storage/v1/b": okHandler(`{"svc":"gcs"}`)}})
	return r
}

func do(r *Router, method, target, host string, headers map[string]string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if host != "" {
		req.Host = host
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestRouterResolution(t *testing.T) {
	r := newAWSRouter(t)
	formCT := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}

	cases := []struct {
		name       string
		method     string
		target     string
		host       string
		headers    map[string]string
		body       string
		wantStatus int
		wantBody   string
	}{
		// 1. Path prefix → strip, dispatch (implicit Action decides the service).
		{"prefix aws + action", "POST", "/aws/", "", formCT, "Action=CreateQueue", 200, `{"svc":"sqs"}`},
		{"prefix aws + target", "POST", "/aws/", "", map[string]string{"X-Amz-Target": "DynamoDB_20120810.ListTables"}, "", 200, `{"svc":"dynamodb"}`},
		{"prefix aws + ecs target", "POST", "/aws/", "", map[string]string{"X-Amz-Target": "AmazonEC2ContainerServiceV20141113.CreateCluster"}, "", 200, `{"svc":"ecs"}`},
		{"prefix aws + wafv2 target", "POST", "/aws/", "", map[string]string{"X-Amz-Target": "AWSWAF_20190729.CreateWebACL"}, "", 200, `{"svc":"wafv2"}`},
		{"prefix aws + ecr target", "POST", "/aws/", "", map[string]string{"X-Amz-Target": "AmazonEC2ContainerRegistry_V20150921.CreateRepository"}, "", 200, `{"svc":"ecr"}`},
		{"prefix aws + kms target", "POST", "/aws/", "", map[string]string{"X-Amz-Target": "TrentService.CreateKey"}, "", 200, `{"svc":"kms"}`},
		{"prefix aws + ssm target", "POST", "/aws/", "", map[string]string{"X-Amz-Target": "AmazonSSM.PutParameter"}, "", 200, `{"svc":"ssm"}`},
		{"prefix aws + events target", "POST", "/aws/", "", map[string]string{"X-Amz-Target": "AWSEvents.PutRule"}, "", 200, `{"svc":"events"}`},
		{"prefix aws + kinesis target", "POST", "/aws/", "", map[string]string{"X-Amz-Target": "Kinesis_20131202.CreateStream"}, "", 200, `{"svc":"kinesis"}`},
		{"prefix aws + states target", "POST", "/aws/", "", map[string]string{"X-Amz-Target": "AWSStepFunctions.CreateStateMachine"}, "", 200, `{"svc":"stepfunctions"}`},
		{"prefix aws + cloudwatch action", "POST", "/aws/", "", formCT, "Action=PutMetricData", 200, `{"svc":"cloudwatch"}`},
		{"implicit monitoring scope", "POST", "/", "", map[string]string{
			"Authorization": "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20240101/us-east-1/monitoring/aws4_request",
		}, "", 200, `{"svc":"cloudwatch"}`},
		{"implicit states scope", "POST", "/", "", map[string]string{
			"Authorization": "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20240101/us-east-1/states/aws4_request",
		}, "", 200, `{"svc":"stepfunctions"}`},
		{"probe eks rest path", "POST", "/aws/clusters", "", nil, "{}", 200, `{"svc":"eks"}`},
		{"prefix azure path probe", "PUT", "/azure/mycontainer", "", nil, "", 200, `{"svc":"blob"}`},
		{"prefix gcp path probe", "POST", "/gcp/storage/v1/b", "", nil, "", 200, `{"svc":"gcs"}`},
		// 2. Host header → full path dispatch.
		{"host header exact", "PUT", "/mycontainer", "azure.localhost", nil, "", 200, `{"svc":"blob"}`},
		{"host header subdomain", "PUT", "/c2", "acct.azure.localhost", nil, "", 200, `{"svc":"blob"}`},
		{"host header with port", "PUT", "/c3", "azure.localhost:1704", nil, "", 200, `{"svc":"blob"}`},
		{"host header aws + action", "POST", "/", "aws.localhost", formCT, "Action=ListTopics", 200, `{"svc":"sns"}`},
		// 3. AWS implicit on the bare host.
		{"implicit x-amz-target", "POST", "/", "", map[string]string{"X-Amz-Target": "DynamoDB_20120810.GetItem"}, "", 200, `{"svc":"dynamodb"}`},
		{"implicit action query", "GET", "/?Action=SendMessage", "", nil, "", 200, `{"svc":"sqs"}`},
		{"implicit action form", "POST", "/", "", formCT, "Action=Publish&TopicArn=x", 200, `{"svc":"sns"}`},
		{"implicit sigv4 scope", "POST", "/", "", map[string]string{
			"Authorization": "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20240101/us-east-1/dynamodb/aws4_request, SignedHeaders=host, Signature=abc",
		}, "", 200, `{"svc":"dynamodb"}`},
		{"implicit sigv4 s3", "GET", "/mybucket", "", map[string]string{
			"Authorization": "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20240101/us-east-1/s3/aws4_request",
		}, "", 200, `{"svc":"s3"}`},
		{"s3 path fallback", "GET", "/somebucket", "", nil, "", 200, `{"svc":"s3"}`},
		// lambda via mux probing under the /aws prefix (REST path, no implicit signal).
		{"probe lambda rest path", "POST", "/aws/2015-03-31/functions", "", nil, "{}", 200, `{"svc":"lambda"}`},
		// 5. Unmatched → 404 JSON.
		{"unknown bare host", "GET", "/", "", nil, "", 404, "unknown service"},
		{"unknown prefix root", "GET", "/aws/", "", nil, "", 404, "unknown service"},
		{"unmatched azure path", "GET", "/azure/nonexistent", "", nil, "", 404, "unknown service"},
		// path-style S3 fallback claims bucket-style paths on the bare host.
		{"s3 fallback two segments", "GET", "/b/k.txt", "", nil, "", 200, `{"svc":"s3"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(r, tc.method, tc.target, tc.host, tc.headers, tc.body)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Fatalf("body = %q, want substring %q", rec.Body.String(), tc.wantBody)
			}
		})
	}
}

func TestRouter404JSONShape(t *testing.T) {
	r := NewRouter(testDeps(t))
	rec := do(r, "POST", "/aws/nonexistent", "", nil, "")
	if rec.Code != 404 {
		t.Fatalf("status = %d", rec.Code)
	}
	var m map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if m["error"] != "unknown service" || m["hint"] != "use /aws/, /azure/, /gcp/ prefixes" {
		t.Fatalf("bad 404 body: %v", m)
	}
}

func TestRouterMiddlewareWritesInspectorAndAudit(t *testing.T) {
	r := NewRouter(testDeps(t))
	r.RegisterHTTP(fakeService{"aws", "sqs", map[string]http.HandlerFunc{"/": okHandler(`{"ok":true}`)}})
	formCT := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}

	// Mutating call → api_requests + audit_logs.
	rec := do(r, "POST", "/aws/", "", formCT, "Action=CreateQueue&QueueName=q")
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	reqs, err := r.deps.Store.ListRequests(10, 0, "aws")
	if err != nil || len(reqs) != 1 {
		t.Fatalf("requests: %+v %v", reqs, err)
	}
	got := reqs[0]
	if got.Service != "sqs" || got.Method != "POST" || got.Status != 200 || got.Path != "/" {
		t.Fatalf("request entry: %+v", got)
	}
	if !strings.Contains(got.RequestBody, "CreateQueue") || !strings.Contains(got.ResponseBody, `"ok":true`) {
		t.Fatalf("bodies not captured: %+v", got)
	}
	aud, err := r.deps.Store.ListAudit(10, 0)
	if err != nil || len(aud) != 1 {
		t.Fatalf("audit: %+v %v", aud, err)
	}
	if aud[0].Action != "POST /" || aud[0].Status != 200 {
		t.Fatalf("audit entry: %+v", aud[0])
	}

	// Non-mutating call → inspector only, no new audit row.
	r2 := NewRouter(testDeps(t))
	r2.RegisterHTTP(fakeService{"aws", "s3", map[string]http.HandlerFunc{"GET /{bucket}": okHandler(`[]`)}})
	rec = do(r2, "GET", "/aws/b1", "", nil, "")
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	aud, _ = r2.deps.Store.ListAudit(10, 0)
	if len(aud) != 0 {
		t.Fatalf("GET must not write audit: %+v", aud)
	}
	reqs, _ = r2.deps.Store.ListRequests(10, 0, "")
	if len(reqs) != 1 || reqs[0].Method != "GET" || reqs[0].Path != "/b1" {
		t.Fatalf("GET request entry: %+v", reqs)
	}
}

func TestRouterPrincipalExtraction(t *testing.T) {
	r := NewRouter(testDeps(t))
	r.RegisterHTTP(fakeService{"aws", "sqs", map[string]http.HandlerFunc{"/": okHandler(`{}`)}})
	do(r, "POST", "/aws/", "", map[string]string{
		"Content-Type":  "application/x-www-form-urlencoded",
		"Authorization": "AWS4-HMAC-SHA256 Credential=NIMBUSLOCALTESTKEY01/20240101/us-east-1/sqs/aws4_request",
	}, "Action=ListQueues")
	reqs, _ := r.deps.Store.ListRequests(10, 0, "")
	if len(reqs) != 1 || reqs[0].Principal != "NIMBUSLOCALTESTKEY01" {
		t.Fatalf("principal: %+v", reqs)
	}
}

func TestRouterRecovery(t *testing.T) {
	r := NewRouter(testDeps(t))
	r.RegisterHTTP(fakeService{"aws", "boom", map[string]http.HandlerFunc{
		"GET /boom": func(w http.ResponseWriter, r *http.Request) { panic("kaboom") },
	}})
	rec := do(r, "GET", "/aws/boom", "", nil, "")
	if rec.Code != 500 {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "internal error") {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestResponseRecorderTruncation(t *testing.T) {
	r := NewRouter(testDeps(t))
	big := strings.Repeat("x", db.MaxCapturedBody+500)
	r.RegisterHTTP(fakeService{"aws", "s3", map[string]http.HandlerFunc{"GET /{bucket}": okHandler(big)}})
	rec := do(r, "GET", "/aws/b", "", nil, "")
	if rec.Body.Len() != len(big) {
		t.Fatalf("client body truncated: got %d want %d", rec.Body.Len(), len(big))
	}
	reqs, _ := r.deps.Store.ListRequests(10, 0, "")
	if len(reqs) != 1 || len(reqs[0].ResponseBody) != db.MaxCapturedBody {
		t.Fatalf("captured body len = %d", len(reqs[0].ResponseBody))
	}
}
