package conformance

// Nimbus API conformance suite v1 (roadmap Phase 1).
//
// TestMain boots ONE ephemeral in-process Nimbus instance via internal/app
// (127.0.0.1:0, temp-dir SQLite) and TestConformance runs a smoke matrix of
// create → get/list → delete operations across every registered provider
// service (63 AWS + 7 Azure + 7 GCP = 77), over raw HTTP with stdlib only.
//
// Ops that exercise the real Docker-backed path are skipped (not failed)
// with a reason when no Docker daemon is reachable; Nimbus simulates those
// services otherwise.
//
// After the run, TestMain writes tests/conformance/report.json and regenerates the
// score table in the all-in-one repository's docs/conformance.md file.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/app"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/dockerx"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

// dockerSkipReason is the recorded reason when a Docker-dependent op is
// skipped.
const dockerSkipReason = "requires a Docker daemon (real container path); Docker unavailable, Nimbus falls back to simulation"

var (
	// endpoint is the base URL of the ephemeral instance ("http://127.0.0.1:PORT").
	endpoint string
	// dockerAvailable records whether a Docker daemon was detected at boot.
	dockerAvailable bool

	// resultsMu guards results, appended by TestConformance subtests and
	// consumed by TestMain's report writer.
	resultsMu sync.Mutex
	results   []ServiceResult
)

func record(res ServiceResult) {
	resultsMu.Lock()
	defer resultsMu.Unlock()
	results = append(results, res)
}

// TestMain boots the ephemeral instance, runs the suite and writes the
// report + regenerated docs table afterwards (even when tests fail).
func TestMain(m *testing.M) {
	os.Exit(runSuite(m))
}

func runSuite(m *testing.M) int {
	tmp, err := os.MkdirTemp("", "nimbus-conformance-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "conformance: mktemp:", err)
		return 1
	}
	defer os.RemoveAll(tmp)

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	a, err := app.New(app.Options{
		Gateway: gateway.Config{Port: "0", DefaultRegion: "us-east-1"},
		DB:      db.Config{SQLitePath: filepath.Join(tmp, "nimbus.db")},
		Logger:  quiet,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "conformance: app.New:", err)
		return 1
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "conformance: listen:", err)
		return 1
	}
	endpoint = "http://" + l.Addr().String()
	serveErr := make(chan error, 1)
	go func() { serveErr <- a.ListenAndServe(l) }()

	if err := waitHealthy(endpoint + "/api/v1/health"); err != nil {
		fmt.Fprintln(os.Stderr, "conformance: health check:", err)
		return 1
	}
	dockerAvailable = dockerx.Detect().Available()

	code := m.Run()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = a.Shutdown(ctx)
	cancel()

	if err := writeArtifacts(); err != nil {
		fmt.Fprintln(os.Stderr, "conformance: write artifacts:", err)
		return 1
	}
	return code
}

// waitHealthy polls url until it answers 200 (5s timeout).
func waitHealthy(url string) error {
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(url) //nolint:bodyclose // closed below
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("instance did not become healthy within 5s")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// writeArtifacts emits tests/conformance/report.json and regenerates the score
// table in the canonical docs/conformance.md file.
func writeArtifacts() error {
	resultsMu.Lock()
	rep := &Report{
		Suite:           "nimbus-conformance",
		Version:         "v1",
		GeneratedAt:     time.Now().UTC(),
		DockerAvailable: dockerAvailable,
		Services:        append([]ServiceResult(nil), results...),
	}
	resultsMu.Unlock()

	if err := WriteReport("report.json", rep); err != nil {
		return err
	}
	// Shared documentation lives at the monorepo root. An isolated emulator
	// image can still emit report.json and skips the page when absent.
	const doc = "../../../../docs/conformance.md"
	if _, err := os.Stat(doc); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := UpdateMarkdown(doc, rep); err != nil {
		return err
	}
	return nil
}

// ---- raw HTTP client helpers (stdlib only) ----

type client struct {
	base string
	hc   *http.Client
}

func newClient() *client {
	return &client{base: endpoint, hc: &http.Client{Timeout: 30 * time.Second}}
}

// do issues one request and returns (status, body).
func (c *client) do(t *testing.T, method, path string, headers map[string]string, body []byte) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, c.base+path, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request %s %s: %v", method, path, err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		t.Fatalf("do %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body %s %s: %v", method, path, err)
	}
	return resp.StatusCode, b
}

// form issues an AWS query-protocol form POST.
func (c *client) form(t *testing.T, path string, form map[string]string) (int, []byte) {
	t.Helper()
	vals := url.Values{}
	for k, v := range form {
		vals.Set(k, v)
	}
	return c.do(t, http.MethodPost, path, map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
	}, []byte(vals.Encode()))
}

// awsJSON issues an AWS JSON-protocol request (X-Amz-Target).
func (c *client) awsJSON(t *testing.T, path, target string, payload any) (int, []byte) {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return c.do(t, http.MethodPost, path, map[string]string{
		"Content-Type": "application/x-amz-json-1.1",
		"X-Amz-Target": target,
	}, b)
}

// jsonReq issues a request with a JSON body.
func (c *client) jsonReq(t *testing.T, method, path, body string) (int, []byte) {
	t.Helper()
	return c.do(t, method, path, map[string]string{"Content-Type": "application/json"}, []byte(body))
}

// sigV4 is a dummy SigV4-style Authorization header (any value is accepted;
// only the credential scope is read for routing).
func sigV4(service string) map[string]string {
	return map[string]string{
		"Authorization": "AWS4-HMAC-SHA256 Credential=test/20240101/us-east-1/" + service + "/aws4_request, SignedHeaders=host, Signature=deadbeef",
	}
}

// wantStatus fails the op unless got is one of wants.
func wantStatus(t *testing.T, got int, body []byte, wants ...int) {
	t.Helper()
	for _, w := range wants {
		if got == w {
			return
		}
	}
	t.Fatalf("status: got %d, want one of %v; body: %s", got, wants, truncate(body))
}

// wantContains fails the op unless body contains every substring.
func wantContains(t *testing.T, body []byte, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(string(body), s) {
			t.Fatalf("body missing %q: %s", s, truncate(body))
		}
	}
}

func truncate(b []byte) string {
	const max = 400
	if len(b) > max {
		return string(b[:max]) + "..."
	}
	return string(b)
}

// between extracts the substring between the first occurrences of a and b.
func between(s, a, b string) string {
	i := strings.Index(s, a)
	if i < 0 {
		return ""
	}
	rest := s[i+len(a):]
	j := strings.Index(rest, b)
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// ---- smoke matrix ----

// smokeOp is one operation in a service's smoke sequence.
type smokeOp struct {
	name string
	// needsDocker marks ops that assert the real container-backed path.
	// They are skipped with a reason when no Docker daemon is reachable.
	needsDocker bool
	run         func(t *testing.T, c *client)
}

type serviceCase struct {
	provider string
	service  string
	ops      []smokeOp
}

// TestConformance runs the smoke matrix: one subtest per provider/service,
// one sub-subtest per operation.
func TestConformance(t *testing.T) {
	for _, svc := range matrix() {
		svc := svc
		t.Run(svc.provider+"/"+svc.service, func(t *testing.T) {
			res := ServiceResult{Provider: svc.provider, Service: svc.service}
			defer func() { record(res) }()
			c := newClient()
			for _, op := range svc.ops {
				if op.needsDocker && !dockerAvailable {
					res.Ops = append(res.Ops, OpResult{Op: op.name, Status: OpSkipped, Reason: dockerSkipReason})
					t.Run(op.name, func(t *testing.T) { t.Skip(dockerSkipReason) })
					continue
				}
				or := OpResult{Op: op.name, Status: OpPassed}
				if !t.Run(op.name, func(t *testing.T) { op.run(t, c) }) {
					or.Status = OpFailed
				}
				res.Ops = append(res.Ops, or)
			}
		})
	}
}

// ---- AWS services (63) ----

func awsS3() serviceCase {
	const bucket = "conf-bucket"
	return serviceCase{provider: "aws", service: "s3", ops: []smokeOp{
		{name: "create-bucket", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodPut, "/aws/"+bucket, sigV4("s3"), nil)
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "list-buckets", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, "/aws/", sigV4("s3"), nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "<Name>"+bucket+"</Name>")
		}},
		{name: "put-object", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodPut, "/aws/"+bucket+"/hello.txt", sigV4("s3"), []byte("hello nimbus"))
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "get-object", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, "/aws/"+bucket+"/hello.txt", sigV4("s3"), nil)
			wantStatus(t, code, body, http.StatusOK)
			if string(body) != "hello nimbus" {
				t.Fatalf("object body: %q", body)
			}
		}},
		{name: "delete-object", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, "/aws/"+bucket+"/hello.txt", sigV4("s3"), nil)
			wantStatus(t, code, body, http.StatusNoContent)
		}},
		{name: "delete-bucket", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, "/aws/"+bucket, sigV4("s3"), nil)
			wantStatus(t, code, body, http.StatusNoContent)
		}},
	}}
}

func awsSQS() serviceCase {
	var queueURL string
	return serviceCase{provider: "aws", service: "sqs", ops: []smokeOp{
		{name: "create-queue", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "CreateQueue", "QueueName": "conf-queue"})
			wantStatus(t, code, body, http.StatusOK)
			queueURL = between(string(body), "<QueueUrl>", "</QueueUrl>")
			if queueURL == "" {
				t.Fatalf("no QueueUrl: %s", body)
			}
		}},
		{name: "list-queues", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "ListQueues"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-queue")
		}},
		{name: "send-message", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{
				"Action": "SendMessage", "QueueUrl": queueURL, "MessageBody": "hello conformance",
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "<MessageId>")
		}},
		{name: "receive-message", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "ReceiveMessage", "QueueUrl": queueURL})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "hello conformance")
		}},
		{name: "delete-queue", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DeleteQueue", "QueueUrl": queueURL})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsSNS() serviceCase {
	var topicARN string
	return serviceCase{provider: "aws", service: "sns", ops: []smokeOp{
		{name: "create-topic", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "CreateTopic", "Name": "conf-topic"})
			wantStatus(t, code, body, http.StatusOK)
			topicARN = between(string(body), "<TopicArn>", "</TopicArn>")
			if topicARN == "" {
				t.Fatalf("no TopicArn: %s", body)
			}
		}},
		{name: "list-topics", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "ListTopics"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, topicARN)
		}},
		{name: "publish", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{
				"Action": "Publish", "TopicArn": topicARN, "Message": "hello conformance",
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "<MessageId>")
		}},
		{name: "delete-topic", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DeleteTopic", "TopicArn": topicARN})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsDynamoDB() serviceCase {
	const table = "conf-table"
	createPayload := map[string]any{
		"TableName": table,
		"KeySchema": []any{map[string]any{"AttributeName": "id", "KeyType": "HASH"}},
		"AttributeDefinitions": []any{
			map[string]any{"AttributeName": "id", "AttributeType": "S"},
		},
		"ProvisionedThroughput": map[string]any{"ReadCapacityUnits": 5, "WriteCapacityUnits": 5},
	}
	return serviceCase{provider: "aws", service: "dynamodb", ops: []smokeOp{
		{name: "create-table", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "DynamoDB_20120810.CreateTable", createPayload)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"TableStatus":"ACTIVE"`)
		}},
		{name: "list-tables", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "DynamoDB_20120810.ListTables", map[string]any{})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, table)
		}},
		{name: "put-item", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "DynamoDB_20120810.PutItem", map[string]any{
				"TableName": table,
				"Item":      map[string]any{"id": map[string]any{"S": "u1"}, "data": map[string]any{"S": "payload-u1"}},
			})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "get-item", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "DynamoDB_20120810.GetItem", map[string]any{
				"TableName": table,
				"Key":       map[string]any{"id": map[string]any{"S": "u1"}},
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "payload-u1")
		}},
		{name: "delete-table", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "DynamoDB_20120810.DeleteTable", map[string]any{"TableName": table})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsLambda() serviceCase {
	var zipB64 string
	return serviceCase{provider: "aws", service: "lambda", ops: []smokeOp{
		{name: "create-function", run: func(t *testing.T, c *client) {
			zipB64 = lambdaZipB64(t)
			code, body := c.do(t, http.MethodPost, "/aws/2015-03-31/functions", sigV4("lambda"),
				[]byte(`{"FunctionName":"conf-fn","Runtime":"python3.12","Handler":"handler.handler","Role":"arn:aws:iam::000000000000:role/x","Code":{"ZipFile":"`+zipB64+`"}}`))
			wantStatus(t, code, body, http.StatusCreated)
			wantContains(t, body, `"FunctionArn"`)
		}},
		{name: "get-function", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, "/aws/2015-03-31/functions/conf-fn", sigV4("lambda"), nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "Configuration")
		}},
		{name: "invoke-function", run: func(t *testing.T, c *client) {
			// Docker → local runtime → simulated chain; every path yields 200.
			code, body := c.do(t, http.MethodPost, "/aws/2015-03-31/functions/conf-fn/invocations", sigV4("lambda"),
				[]byte(`{"k":"v"}`))
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "delete-function", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, "/aws/2015-03-31/functions/conf-fn", sigV4("lambda"), nil)
			wantStatus(t, code, body, http.StatusNoContent)
		}},
	}}
}

func awsIAM() serviceCase {
	return serviceCase{provider: "aws", service: "iam", ops: []smokeOp{
		{name: "create-user", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "CreateUser", "UserName": "conf-user"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "user/conf-user")
		}},
		{name: "list-users", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "ListUsers"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-user")
		}},
		{name: "delete-user", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DeleteUser", "UserName": "conf-user"})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsSTS() serviceCase {
	return serviceCase{provider: "aws", service: "sts", ops: []smokeOp{
		{name: "get-caller-identity", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "GetCallerIdentity"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "<Account>000000000000</Account>")
		}},
		{name: "assume-role", run: func(t *testing.T, c *client) {
			// STS has no persistent resources of its own; create a role via
			// IAM first, assume it, then clean up.
			code, body := c.form(t, "/aws/", map[string]string{
				"Action": "CreateRole", "RoleName": "conf-role",
				"AssumeRolePolicyDocument": `{"Version":"2012-10-17"}`,
			})
			wantStatus(t, code, body, http.StatusOK)
			defer c.form(t, "/aws/", map[string]string{"Action": "DeleteRole", "RoleName": "conf-role"}) //nolint:errcheck // best-effort cleanup
			code, body = c.form(t, "/aws/", map[string]string{
				"Action": "AssumeRole", "RoleArn": "arn:aws:iam::000000000000:role/conf-role", "RoleSessionName": "conf",
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "<AccessKeyId>ASIA", "<SessionToken>")
		}},
	}}
}

func awsEC2() serviceCase {
	var vpcID string
	return serviceCase{provider: "aws", service: "ec2", ops: []smokeOp{
		{name: "create-vpc", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "CreateVpc", "CidrBlock": "10.99.0.0/16"})
			wantStatus(t, code, body, http.StatusOK)
			vpcID = between(string(body), "<vpcId>", "</vpcId>")
			if !strings.HasPrefix(vpcID, "vpc-") {
				t.Fatalf("no vpcId: %s", body)
			}
		}},
		{name: "describe-vpcs", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DescribeVpcs"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, vpcID)
		}},
		{name: "delete-vpc", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DeleteVpc", "VpcId": vpcID})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsECS() serviceCase {
	var taskDefinitionARN, taskARN string
	target := func(t *testing.T, c *client, operation string, payload any) (int, []byte) {
		t.Helper()
		return c.awsJSON(t, "/aws/", "AmazonEC2ContainerServiceV20141113."+operation, payload)
	}
	return serviceCase{provider: "aws", service: "ecs", ops: []smokeOp{
		{name: "create-cluster", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "CreateCluster", map[string]any{"clusterName": "conf-ecs"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"clusterName":"conf-ecs"`, `"status":"ACTIVE"`)
		}},
		{name: "register-task-definition", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "RegisterTaskDefinition", map[string]any{
				"family": "conf-web",
				"containerDefinitions": []any{map[string]any{
					"name": "web", "image": "nginx:alpine", "essential": true,
				}},
			})
			wantStatus(t, code, body, http.StatusOK)
			taskDefinitionARN = between(string(body), `"taskDefinitionArn":"`, `"`)
			if taskDefinitionARN == "" {
				t.Fatalf("no taskDefinitionArn: %s", body)
			}
		}},
		{name: "create-service", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "CreateService", map[string]any{
				"cluster": "conf-ecs", "serviceName": "conf-service",
				"taskDefinition": taskDefinitionARN, "desiredCount": 1,
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"serviceName":"conf-service"`, `"runningCount":1`)
		}},
		{name: "run-and-describe-task", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "RunTask", map[string]any{
				"cluster": "conf-ecs", "taskDefinition": taskDefinitionARN, "count": 1,
			})
			wantStatus(t, code, body, http.StatusOK)
			taskARN = between(string(body), `"taskArn":"`, `"`)
			if taskARN == "" {
				t.Fatalf("no taskArn: %s", body)
			}
			code, body = target(t, c, "DescribeTasks", map[string]any{
				"cluster": "conf-ecs", "tasks": []string{taskARN},
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, taskARN, `"simulated":true`)
		}},
		{name: "stop-task", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "StopTask", map[string]any{
				"cluster": "conf-ecs", "task": taskARN, "reason": "conformance cleanup",
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"lastStatus":"STOPPED"`)
		}},
		{name: "delete-service", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "DeleteService", map[string]any{
				"cluster": "conf-ecs", "service": "conf-service", "force": true,
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"status":"INACTIVE"`)
		}},
		{name: "delete-cluster", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "DeleteCluster", map[string]any{"cluster": "conf-ecs"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"status":"INACTIVE"`)
		}},
	}}
}

func awsEKS() serviceCase {
	clusterPath := "/aws/clusters/conf-eks"
	return serviceCase{provider: "aws", service: "eks", ops: []smokeOp{
		{name: "create-cluster", run: func(t *testing.T, c *client) {
			code, body := c.jsonReq(t, http.MethodPost, "/aws/clusters", `{
				"name":"conf-eks",
				"roleArn":"arn:aws:iam::000000000000:role/conf-eks",
				"resourcesVpcConfig":{"subnetIds":["subnet-a","subnet-b"]}
			}`)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"name":"conf-eks"`, `"status":"ACTIVE"`)
		}},
		{name: "list-clusters", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, "/aws/clusters", sigV4("eks"), nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-eks")
		}},
		{name: "create-nodegroup", run: func(t *testing.T, c *client) {
			code, body := c.jsonReq(t, http.MethodPost, clusterPath+"/node-groups", `{
				"nodegroupName":"workers","subnets":["subnet-a"],
				"nodeRole":"arn:aws:iam::000000000000:role/conf-workers"
			}`)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"nodegroupName":"workers"`, `"status":"ACTIVE"`)
		}},
		{name: "create-and-update-addon", run: func(t *testing.T, c *client) {
			code, body := c.jsonReq(t, http.MethodPost, clusterPath+"/addons", `{
				"addonName":"vpc-cni","addonVersion":"v1.19.0-eksbuild.1"
			}`)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"addonName":"vpc-cni"`)
			code, body = c.jsonReq(t, http.MethodPost, clusterPath+"/addons/vpc-cni/update",
				`{"addonVersion":"v1.19.2-eksbuild.1"}`)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"status":"Successful"`)
		}},
		{name: "describe-cluster", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, clusterPath, sigV4("eks"), nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"endpoint"`, `"simulated"`)
		}},
		{name: "delete-cluster", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, clusterPath, sigV4("eks"), nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"status":"DELETING"`)
		}},
		{name: "docker-backed-cluster", needsDocker: true, run: func(t *testing.T, c *client) {
			const dockerPath = "/aws/clusters/conf-eks-docker"
			code, body := c.jsonReq(t, http.MethodPost, "/aws/clusters", `{
				"name":"conf-eks-docker",
				"roleArn":"arn:aws:iam::000000000000:role/conf-eks",
				"resourcesVpcConfig":{"subnetIds":["subnet-a"]}
			}`)
			wantStatus(t, code, body, http.StatusOK)
			defer c.do(t, http.MethodDelete, dockerPath, sigV4("eks"), nil) //nolint:errcheck // best-effort cleanup
			assertResourceSimulated(t, c, "aws", "eks", "conf-eks-docker", false)
			assertResourceDockerHealthy(t, c, "aws", "eks", "conf-eks-docker")
		}},
	}}
}

func awsRDS() serviceCase {
	return serviceCase{provider: "aws", service: "rds", ops: []smokeOp{
		{name: "create-db-instance", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{
				"Action": "CreateDBInstance", "DBInstanceIdentifier": "conf-db", "Engine": "postgres",
				"DBInstanceClass": "db.t3.micro", "MasterUsername": "pg",
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "<DBInstanceStatus>available</DBInstanceStatus>")
		}},
		{name: "describe-db-instances", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DescribeDBInstances"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-db")
		}},
		{name: "delete-db-instance", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "DeleteDBInstance", "DBInstanceIdentifier": "conf-db"})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "docker-backed-instance", needsDocker: true, run: func(t *testing.T, c *client) {
			// Real postgres container path: registry attributes must show
			// simulated:false.
			code, body := c.form(t, "/aws/", map[string]string{
				"Action": "CreateDBInstance", "DBInstanceIdentifier": "conf-db-docker", "Engine": "postgres",
				"DBInstanceClass": "db.t3.micro", "MasterUsername": "pg", "MasterUserPassword": "nimbus",
			})
			wantStatus(t, code, body, http.StatusOK)
			defer c.form(t, "/aws/", map[string]string{"Action": "DeleteDBInstance", "DBInstanceIdentifier": "conf-db-docker"}) //nolint:errcheck
			assertResourceSimulated(t, c, "aws", "rds", "conf-db-docker", false)
		}},
	}}
}

func awsSecretsManager() serviceCase {
	return serviceCase{provider: "aws", service: "secretsmanager", ops: []smokeOp{
		{name: "create-secret", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "secretsmanager.CreateSecret", map[string]any{
				"Name": "conf-secret", "SecretString": "s3cr3t",
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"ARN"`)
		}},
		{name: "get-secret-value", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "secretsmanager.GetSecretValue", map[string]any{"SecretId": "conf-secret"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"SecretString":"s3cr3t"`)
		}},
		{name: "list-secrets", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "secretsmanager.ListSecrets", map[string]any{})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-secret")
		}},
		{name: "delete-secret", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "secretsmanager.DeleteSecret", map[string]any{
				"SecretId": "conf-secret", "ForceDeleteWithoutRecovery": true,
			})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsLogs() serviceCase {
	const group = "/conf/logs"
	return serviceCase{provider: "aws", service: "logs", ops: []smokeOp{
		{name: "create-log-group", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "logs_20140328.CreateLogGroup", map[string]any{"logGroupName": group})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "describe-log-groups", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "logs_20140328.DescribeLogGroups", map[string]any{})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, group)
		}},
		{name: "put-and-get-log-events", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "logs_20140328.CreateLogStream", map[string]any{
				"logGroupName": group, "logStreamName": "s1",
			})
			wantStatus(t, code, body, http.StatusOK)
			code, body = c.awsJSON(t, "/aws/", "logs_20140328.PutLogEvents", map[string]any{
				"logGroupName": group, "logStreamName": "s1",
				"logEvents": []any{map[string]any{"timestamp": 1000, "message": "hello conformance"}},
			})
			wantStatus(t, code, body, http.StatusOK)
			code, body = c.awsJSON(t, "/aws/", "logs_20140328.GetLogEvents", map[string]any{
				"logGroupName": group, "logStreamName": "s1", "startFromHead": true,
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "hello conformance")
		}},
		{name: "delete-log-group", run: func(t *testing.T, c *client) {
			code, body := c.awsJSON(t, "/aws/", "logs_20140328.DeleteLogGroup", map[string]any{"logGroupName": group})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsWAFv2() serviceCase {
	var id, webACLARN, lockToken string
	target := func(t *testing.T, c *client, operation string, payload any) (int, []byte) {
		t.Helper()
		return c.awsJSON(t, "/aws/", "AWSWAF_20190729."+operation, payload)
	}
	return serviceCase{provider: "aws", service: "wafv2", ops: []smokeOp{
		{name: "create-web-acl", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "CreateWebACL", map[string]any{
				"Name": "conf-acl", "Scope": "REGIONAL",
				"DefaultAction": map[string]any{"Allow": map[string]any{}}, "Rules": []any{},
				"VisibilityConfig": map[string]any{
					"CloudWatchMetricsEnabled": false, "MetricName": "conf-acl", "SampledRequestsEnabled": false,
				},
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"Summary"`)
			id = between(string(body), `"Id":"`, `"`)
			webACLARN = between(string(body), `"ARN":"`, `"`)
			lockToken = between(string(body), `"LockToken":"`, `"`)
			if id == "" || webACLARN == "" || lockToken == "" {
				t.Fatalf("incomplete Web ACL summary: %s", body)
			}
		}},
		{name: "get-web-acl", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "GetWebACL", map[string]any{
				"Name": "conf-acl", "Id": id, "Scope": "REGIONAL",
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, webACLARN, lockToken)
		}},
		{name: "update-web-acl", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "UpdateWebACL", map[string]any{
				"Name": "conf-acl", "Id": id, "Scope": "REGIONAL", "LockToken": lockToken,
				"DefaultAction": map[string]any{"Block": map[string]any{}}, "Rules": []any{},
				"VisibilityConfig": map[string]any{
					"CloudWatchMetricsEnabled": false, "MetricName": "conf-acl", "SampledRequestsEnabled": false,
				},
			})
			wantStatus(t, code, body, http.StatusOK)
			lockToken = between(string(body), `"NextLockToken":"`, `"`)
			if lockToken == "" {
				t.Fatalf("no NextLockToken: %s", body)
			}
		}},
		{name: "associate-and-resolve-web-acl", run: func(t *testing.T, c *client) {
			resourceARN := "arn:aws:elasticloadbalancing:us-east-1:000000000000:loadbalancer/app/conf/1234"
			code, body := target(t, c, "AssociateWebACL", map[string]any{
				"WebACLArn": webACLARN, "ResourceArn": resourceARN,
			})
			wantStatus(t, code, body, http.StatusOK)
			code, body = target(t, c, "GetWebACLForResource", map[string]any{"ResourceArn": resourceARN})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, webACLARN)
			code, body = target(t, c, "DisassociateWebACL", map[string]any{"ResourceArn": resourceARN})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "delete-web-acl", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "DeleteWebACL", map[string]any{
				"Name": "conf-acl", "Id": id, "Scope": "REGIONAL", "LockToken": lockToken,
			})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsECR() serviceCase {
	target := func(t *testing.T, c *client, operation string, payload any) (int, []byte) {
		t.Helper()
		return c.awsJSON(t, "/aws/", "AmazonEC2ContainerRegistry_V20150921."+operation, payload)
	}
	return serviceCase{provider: "aws", service: "ecr", ops: []smokeOp{
		{name: "create-repository", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "CreateRepository", map[string]any{"repositoryName": "conf-images"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"repositoryName":"conf-images"`)
		}},
		{name: "put-and-list-image", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "PutImage", map[string]any{"repositoryName": "conf-images", "imageManifest": `{}`, "imageTag": "latest"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"imageDigest":"sha256:`)
			code, body = target(t, c, "DescribeImages", map[string]any{"repositoryName": "conf-images"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"latest"`)
		}},
		{name: "delete-repository", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "DeleteRepository", map[string]any{"repositoryName": "conf-images", "force": true})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsKMS() serviceCase {
	var keyID string
	target := func(t *testing.T, c *client, operation string, payload any) (int, []byte) {
		t.Helper()
		return c.awsJSON(t, "/aws/", "TrentService."+operation, payload)
	}
	return serviceCase{provider: "aws", service: "kms", ops: []smokeOp{
		{name: "create-key", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "CreateKey", map[string]any{"Description": "conformance"})
			wantStatus(t, code, body, http.StatusOK)
			keyID = between(string(body), `"KeyId":"`, `"`)
			if keyID == "" {
				t.Fatalf("no KeyId: %s", body)
			}
		}},
		{name: "encrypt-and-decrypt", run: func(t *testing.T, c *client) {
			plaintext := base64.StdEncoding.EncodeToString([]byte("conformance"))
			code, body := target(t, c, "Encrypt", map[string]any{"KeyId": keyID, "Plaintext": plaintext})
			wantStatus(t, code, body, http.StatusOK)
			ciphertext := between(string(body), `"CiphertextBlob":"`, `"`)
			if ciphertext == "" {
				t.Fatalf("no CiphertextBlob: %s", body)
			}
			code, body = target(t, c, "Decrypt", map[string]any{"CiphertextBlob": ciphertext})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, plaintext)
		}},
		{name: "list-keys", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "ListKeys", map[string]any{})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, keyID)
		}},
		{name: "schedule-key-deletion", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "ScheduleKeyDeletion", map[string]any{"KeyId": keyID, "PendingWindowInDays": 7})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"DeletionDate"`)
		}},
	}}
}

func awsSSM() serviceCase {
	target := func(t *testing.T, c *client, operation string, payload any) (int, []byte) {
		t.Helper()
		return c.awsJSON(t, "/aws/", "AmazonSSM."+operation, payload)
	}
	return serviceCase{provider: "aws", service: "ssm", ops: []smokeOp{
		{name: "put-parameter", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "PutParameter", map[string]any{"Name": "/conf/value", "Value": "payload", "Type": "String"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"Version":1`)
		}},
		{name: "get-and-list-parameter", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "GetParameter", map[string]any{"Name": "/conf/value"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"Value":"payload"`)
			code, body = target(t, c, "GetParametersByPath", map[string]any{"Path": "/conf", "Recursive": true})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "/conf/value")
		}},
		{name: "delete-parameter", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "DeleteParameter", map[string]any{"Name": "/conf/value"})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsEventBridge() serviceCase {
	target := func(t *testing.T, c *client, operation string, payload any) (int, []byte) {
		t.Helper()
		return c.awsJSON(t, "/aws/", "AWSEvents."+operation, payload)
	}
	return serviceCase{provider: "aws", service: "events", ops: []smokeOp{
		{name: "put-rule", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "PutRule", map[string]any{"Name": "conf-rule", "EventPattern": `{\"source\":[\"conf\"]}`})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "rule/conf-rule")
		}},
		{name: "put-target-and-event", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "PutTargets", map[string]any{"Rule": "conf-rule", "Targets": []any{map[string]any{"Id": "sink", "Arn": "arn:aws:sqs:us-east-1:000000000000:sink"}}})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"FailedEntryCount":0`)
			code, body = target(t, c, "PutEvents", map[string]any{"Entries": []any{map[string]any{"Source": "conf", "DetailType": "Test", "Detail": `{}`}}})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"EventId"`)
		}},
		{name: "delete-rule", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "DeleteRule", map[string]any{"Name": "conf-rule"})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsKinesis() serviceCase {
	var iterator string
	target := func(t *testing.T, c *client, operation string, payload any) (int, []byte) {
		t.Helper()
		return c.awsJSON(t, "/aws/", "Kinesis_20131202."+operation, payload)
	}
	return serviceCase{provider: "aws", service: "kinesis", ops: []smokeOp{
		{name: "create-stream", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "CreateStream", map[string]any{"StreamName": "conf-stream", "ShardCount": 1})
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "put-record", run: func(t *testing.T, c *client) {
			data := base64.StdEncoding.EncodeToString([]byte("hello"))
			code, body := target(t, c, "PutRecord", map[string]any{"StreamName": "conf-stream", "PartitionKey": "p1", "Data": data})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"SequenceNumber":"1"`)
		}},
		{name: "read-record", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "GetShardIterator", map[string]any{"StreamName": "conf-stream", "ShardId": "shardId-000000000000", "ShardIteratorType": "TRIM_HORIZON"})
			wantStatus(t, code, body, http.StatusOK)
			iterator = between(string(body), `"ShardIterator":"`, `"`)
			code, body = target(t, c, "GetRecords", map[string]any{"ShardIterator": iterator})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, base64.StdEncoding.EncodeToString([]byte("hello")))
		}},
		{name: "delete-stream", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "DeleteStream", map[string]any{"StreamName": "conf-stream"})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func awsCloudWatch() serviceCase {
	return serviceCase{provider: "aws", service: "cloudwatch", ops: []smokeOp{
		{name: "put-metric-data", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{
				"Action": "PutMetricData", "Namespace": "Nimbus/Conformance",
				"MetricData.member.1.MetricName": "Requests", "MetricData.member.1.Value": "9", "MetricData.member.1.Unit": "Count",
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "PutMetricDataResponse")
		}},
		{name: "list-metrics", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{"Action": "ListMetrics", "Namespace": "Nimbus/Conformance"})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "Requests")
		}},
		{name: "get-metric-statistics", run: func(t *testing.T, c *client) {
			code, body := c.form(t, "/aws/", map[string]string{
				"Action": "GetMetricStatistics", "Namespace": "Nimbus/Conformance", "MetricName": "Requests",
				"Statistics.member.1": "Average", "StartTime": "2000-01-01T00:00:00Z", "EndTime": "2100-01-01T00:00:00Z", "Period": "60",
			})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "<Average>9</Average>")
		}},
	}}
}

func awsStepFunctions() serviceCase {
	var machineARN, executionARN string
	target := func(t *testing.T, c *client, operation string, payload any) (int, []byte) {
		t.Helper()
		return c.awsJSON(t, "/aws/", "AWSStepFunctions."+operation, payload)
	}
	return serviceCase{provider: "aws", service: "stepfunctions", ops: []smokeOp{
		{name: "create-state-machine", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "CreateStateMachine", map[string]any{
				"name": "conf-workflow", "roleArn": "arn:aws:iam::000000000000:role/sfn",
				"definition": `{\"StartAt\":\"Done\",\"States\":{\"Done\":{\"Type\":\"Succeed\"}}}`,
			})
			wantStatus(t, code, body, http.StatusOK)
			machineARN = between(string(body), `"stateMachineArn":"`, `"`)
			if machineARN == "" {
				t.Fatalf("no stateMachineArn: %s", body)
			}
		}},
		{name: "start-and-describe-execution", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "StartExecution", map[string]any{"stateMachineArn": machineARN, "name": "run-1", "input": `{\"ok\":true}`})
			wantStatus(t, code, body, http.StatusOK)
			executionARN = between(string(body), `"executionArn":"`, `"`)
			code, body = target(t, c, "DescribeExecution", map[string]any{"executionArn": executionARN})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"status":"SUCCEEDED"`)
		}},
		{name: "execution-history", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "GetExecutionHistory", map[string]any{"executionArn": executionARN})
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "ExecutionSucceeded")
		}},
		{name: "delete-state-machine", run: func(t *testing.T, c *client) {
			code, body := target(t, c, "DeleteStateMachine", map[string]any{"stateMachineArn": machineARN})
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

// ---- Azure services (7) ----

const azureSub = "00000000-0000-0000-0000-000000000000" // azure.DefaultSubscriptionID

func azureResourceGroups() serviceCase {
	base := "/azure/subscriptions/" + azureSub + "/resourceGroups"
	return serviceCase{provider: "azure", service: "resourcegroups", ops: []smokeOp{
		{name: "create-resource-group", run: func(t *testing.T, c *client) {
			code, body := c.jsonReq(t, http.MethodPut, base+"/conf-rg?api-version=2022-09-01",
				`{"location":"eastus","tags":{"suite":"conformance"}}`)
			wantStatus(t, code, body, http.StatusCreated)
			wantContains(t, body, `"conf-rg"`, `"provisioningState":"Succeeded"`)
		}},
		{name: "get-resource-group", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, base+"/conf-rg?api-version=2022-09-01", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"conf-rg"`)
		}},
		{name: "list-resource-groups", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, base+"?api-version=2022-09-01", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"conf-rg"`)
		}},
		{name: "delete-resource-group", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, base+"/conf-rg?api-version=2022-09-01", nil, nil)
			wantStatus(t, code, body, http.StatusOK, http.StatusAccepted, http.StatusNoContent)
		}},
	}}
}

func azureKeyVault() serviceCase {
	vaultPath := "/azure/subscriptions/" + azureSub + "/resourceGroups/conf-kv-rg/providers/Microsoft.KeyVault/vaults/confvault"
	dataPlane := "/azure/vaults/confvault/secrets/conf-secret"
	return serviceCase{provider: "azure", service: "keyvault", ops: []smokeOp{
		{name: "create-vault", run: func(t *testing.T, c *client) {
			code, body := c.jsonReq(t, http.MethodPut, vaultPath+"?api-version=2023-07-01",
				`{"location":"eastus","properties":{"sku":{"family":"A","name":"standard"},"tenantId":"`+azureSub+`","accessPolicies":[]}}`)
			wantStatus(t, code, body, http.StatusCreated)
			wantContains(t, body, "confvault.vault.azure.net")
		}},
		{name: "set-secret", run: func(t *testing.T, c *client) {
			code, body := c.jsonReq(t, http.MethodPut, dataPlane+"?api-version=7.4", `{"value":"s3cret-v1"}`)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"value":"s3cret-v1"`)
		}},
		{name: "get-secret", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, dataPlane+"?api-version=7.4", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"value":"s3cret-v1"`)
		}},
		{name: "list-secrets", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, "/azure/vaults/confvault/secrets?api-version=7.4", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-secret")
		}},
		{name: "delete-secret", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, dataPlane+"?api-version=7.4", nil, nil)
			wantStatus(t, code, body, http.StatusOK, http.StatusNoContent)
		}},
		{name: "delete-vault", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, vaultPath+"?api-version=2023-07-01", nil, nil)
			wantStatus(t, code, body, http.StatusOK, http.StatusAccepted, http.StatusNoContent)
		}},
	}}
}

// azureARM builds the canonical create → get → list → delete ops for one
// ARM resource family (network, containerregistry, functions, aks share the
// generic ARM implementation).
func azureARM(service, rg, providerPath, name, body string, getContains ...string) []smokeOp {
	path := "/azure/subscriptions/" + azureSub + "/resourceGroups/" + rg + "/providers/" + providerPath + "/" + name
	return []smokeOp{
		{name: "create", run: func(t *testing.T, c *client) {
			code, resp := c.jsonReq(t, http.MethodPut, path+"?api-version=2024-01-01", body)
			wantStatus(t, code, resp, http.StatusCreated)
		}},
		{name: "get", run: func(t *testing.T, c *client) {
			code, resp := c.do(t, http.MethodGet, path+"?api-version=2024-01-01", nil, nil)
			wantStatus(t, code, resp, http.StatusOK)
			wantContains(t, resp, getContains...)
		}},
		{name: "list", run: func(t *testing.T, c *client) {
			listPath := path[:strings.LastIndex(path, "/")]
			code, resp := c.do(t, http.MethodGet, listPath+"?api-version=2024-01-01", nil, nil)
			wantStatus(t, code, resp, http.StatusOK)
			wantContains(t, resp, name)
		}},
		{name: "delete", run: func(t *testing.T, c *client) {
			code, resp := c.do(t, http.MethodDelete, path+"?api-version=2024-01-01", nil, nil)
			wantStatus(t, code, resp, http.StatusOK, http.StatusAccepted, http.StatusNoContent)
		}},
	}
}

func azureNetwork() serviceCase {
	ops := azureARM("network", "conf-net-rg", "Microsoft.Network/virtualNetworks", "conf-vnet",
		`{"location":"eastus","properties":{"addressSpace":{"addressPrefixes":["10.77.0.0/16"]}}}`,
		`"Microsoft.Network/virtualNetworks"`, `"conf-vnet"`)
	return serviceCase{provider: "azure", service: "network",
		ops: append(ops, smokeOp{name: "delete-rg", run: func(t *testing.T, c *client) {
			c.do(t, http.MethodDelete, "/azure/subscriptions/"+azureSub+"/resourceGroups/conf-net-rg", nil, nil) // best-effort cleanup
		}})}
}

func azureContainerRegistry() serviceCase {
	ops := azureARM("containerregistry", "conf-acr-rg", "Microsoft.ContainerRegistry/registries", "confregistry",
		`{"location":"eastus","sku":{"name":"Standard"}}`,
		`"Microsoft.ContainerRegistry/registries"`, "confregistry.azurecr.io")
	// Data-plane catalog op between list and delete.
	out := append([]smokeOp{}, ops[:3]...)
	out = append(out, smokeOp{name: "catalog", run: func(t *testing.T, c *client) {
		code, resp := c.do(t, http.MethodGet, "/azure/acr/v1/_catalog", nil, nil)
		wantStatus(t, code, resp, http.StatusOK)
		wantContains(t, resp, `"repositories"`)
	}})
	out = append(out, ops[3])
	out = append(out, smokeOp{name: "delete-rg", run: func(t *testing.T, c *client) {
		c.do(t, http.MethodDelete, "/azure/subscriptions/"+azureSub+"/resourceGroups/conf-acr-rg", nil, nil)
	}})
	return serviceCase{provider: "azure", service: "containerregistry", ops: out}
}

func azureFunctions() serviceCase {
	ops := azureARM("functions", "conf-fn-rg", "Microsoft.Web/sites", "conf-func-app",
		`{"location":"eastus","kind":"functionapp,linux","properties":{}}`,
		`"Microsoft.Web/sites"`, "conf-func-app.azurewebsites.net")
	out := append([]smokeOp{}, ops[:3]...)
	out = append(out, smokeOp{name: "invoke-function", run: func(t *testing.T, c *client) {
		code, resp := c.jsonReq(t, http.MethodPost,
			"/azure/subscriptions/"+azureSub+"/resourceGroups/conf-fn-rg/providers/Microsoft.Web/sites/conf-func-app/functions/HttpTrigger1/invoke",
			`{"name":"nimbus"}`)
		wantStatus(t, code, resp, http.StatusOK)
		wantContains(t, resp, `"simulated":true`)
	}})
	out = append(out, ops[3])
	out = append(out, smokeOp{name: "delete-rg", run: func(t *testing.T, c *client) {
		c.do(t, http.MethodDelete, "/azure/subscriptions/"+azureSub+"/resourceGroups/conf-fn-rg", nil, nil)
	}})
	return serviceCase{provider: "azure", service: "functions", ops: out}
}

func azureAKS() serviceCase {
	clusterPath := "/azure/subscriptions/" + azureSub + "/resourceGroups/conf-aks-rg/providers/Microsoft.ContainerService/managedClusters/conf-cluster"
	ops := azureARM("aks", "conf-aks-rg", "Microsoft.ContainerService/managedClusters", "conf-cluster",
		`{"location":"eastus","properties":{"dnsPrefix":"conf","agentPoolProfiles":[{"name":"agentpool","count":1,"vmSize":"Standard_DS2_v2"}]}}`,
		`"Microsoft.ContainerService/managedClusters"`, `"provisioningState":"Succeeded"`)
	out := append([]smokeOp{}, ops[:3]...)
	out = append(out, smokeOp{name: "list-cluster-credentials", run: func(t *testing.T, c *client) {
		code, resp := c.do(t, http.MethodPost, clusterPath+"/listClusterUserCredential?api-version=2024-01-01", nil, nil)
		wantStatus(t, code, resp, http.StatusOK)
		wantContains(t, resp, "kubeconfigs")
	}})
	out = append(out, ops[3])
	out = append(out,
		smokeOp{name: "docker-backed-cluster", needsDocker: true, run: func(t *testing.T, c *client) {
			// Real k3s container path: cluster must not be marked simulated.
			p := "/azure/subscriptions/" + azureSub + "/resourceGroups/conf-aks-rg/providers/Microsoft.ContainerService/managedClusters/conf-cluster-dk"
			code, resp := c.jsonReq(t, http.MethodPut, p+"?api-version=2024-01-01",
				`{"location":"eastus","properties":{"dnsPrefix":"confdk"}}`)
			wantStatus(t, code, resp, http.StatusCreated)
			defer c.do(t, http.MethodDelete, p+"?api-version=2024-01-01", nil, nil) //nolint:errcheck
			code, resp = c.do(t, http.MethodGet, p+"?api-version=2024-01-01", nil, nil)
			wantStatus(t, code, resp, http.StatusOK)
			if strings.Contains(string(resp), `"simulated":true`) {
				t.Fatalf("cluster unexpectedly simulated with Docker available: %s", truncate(resp))
			}
			assertResourceDockerHealthy(t, c, "azure", "aks", "conf-cluster-dk")
		}},
		smokeOp{name: "delete-rg", run: func(t *testing.T, c *client) {
			c.do(t, http.MethodDelete, "/azure/subscriptions/"+azureSub+"/resourceGroups/conf-aks-rg", nil, nil)
		}},
	)
	return serviceCase{provider: "azure", service: "aks", ops: out}
}

func azureBlob() serviceCase {
	return serviceCase{provider: "azure", service: "blob", ops: []smokeOp{
		{name: "create-container", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodPut, "/azure/conf-container?restype=container", nil, nil)
			wantStatus(t, code, body, http.StatusCreated)
		}},
		{name: "list-containers", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, "/azure/?comp=list", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "<Name>conf-container</Name>")
		}},
		{name: "put-blob", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodPut, "/azure/conf-container/hello.txt",
				map[string]string{"Content-Type": "text/plain", "x-ms-blob-type": "BlockBlob"},
				[]byte("hello azure"))
			wantStatus(t, code, body, http.StatusCreated)
		}},
		{name: "get-blob", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, "/azure/conf-container/hello.txt", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			if string(body) != "hello azure" {
				t.Fatalf("blob body: %q", body)
			}
		}},
		{name: "delete-blob", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, "/azure/conf-container/hello.txt", nil, nil)
			wantStatus(t, code, body, http.StatusAccepted)
		}},
		{name: "delete-container", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, "/azure/conf-container?restype=container", nil, nil)
			wantStatus(t, code, body, http.StatusAccepted)
		}},
	}}
}

// ---- GCP services (7) ----

const gcpProject = "nimbus-project"

func gcpPubSub() serviceCase {
	topics := "/gcp/v1/projects/" + gcpProject + "/topics"
	subs := "/gcp/v1/projects/" + gcpProject + "/subscriptions"
	return serviceCase{provider: "gcp", service: "pubsub", ops: []smokeOp{
		{name: "create-topic", run: func(t *testing.T, c *client) {
			code, body := c.jsonReq(t, http.MethodPut, topics+"/conf-topic", `{"labels":{"suite":"conformance"}}`)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "projects/"+gcpProject+"/topics/conf-topic")
		}},
		{name: "list-topics", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, topics, nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-topic")
		}},
		{name: "publish-pull-ack", run: func(t *testing.T, c *client) {
			code, body := c.jsonReq(t, http.MethodPut, subs+"/conf-sub",
				`{"topic":"projects/`+gcpProject+`/topics/conf-topic","ackDeadlineSeconds":10}`)
			wantStatus(t, code, body, http.StatusOK)
			defer c.do(t, http.MethodDelete, subs+"/conf-sub", nil, nil) //nolint:errcheck
			code, body = c.jsonReq(t, http.MethodPost, topics+"/conf-topic:publish",
				`{"messages":[{"data":"aGVsbG8gY29uZm9ybWFuY2U="}]}`)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "messageIds")
			code, body = c.jsonReq(t, http.MethodPost, subs+"/conf-sub:pull", `{"maxMessages":1}`)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "aGVsbG8gY29uZm9ybWFuY2U=")
			ackID := between(string(body), `"ackId":"`, `"`)
			if ackID == "" {
				t.Fatalf("no ackId: %s", body)
			}
			code, body = c.jsonReq(t, http.MethodPost, subs+"/conf-sub:acknowledge", `{"ackIds":["`+ackID+`"]}`)
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "delete-topic", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, topics+"/conf-topic", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func gcpFirestore() serviceCase {
	base := "/gcp/v1/projects/" + gcpProject + "/databases/(default)/documents/conf_items"
	return serviceCase{provider: "gcp", service: "firestore", ops: []smokeOp{
		{name: "create-document", run: func(t *testing.T, c *client) {
			code, body := c.jsonReq(t, http.MethodPost, base+"?documentId=item1",
				`{"fields":{"name":{"stringValue":"alpha"},"pop":{"integerValue":"100"}}}`)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "documents/conf_items/item1")
		}},
		{name: "get-document", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, base+"/item1", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "alpha")
		}},
		{name: "list-documents", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, base, nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "item1")
		}},
		{name: "delete-document", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, base+"/item1", nil, nil)
			wantStatus(t, code, body, http.StatusOK, http.StatusNoContent)
		}},
	}}
}

func gcpSecretManager() serviceCase {
	base := "/gcp/v1/projects/" + gcpProject + "/secrets"
	return serviceCase{provider: "gcp", service: "secretmanager", ops: []smokeOp{
		{name: "create-secret", run: func(t *testing.T, c *client) {
			code, body := c.jsonReq(t, http.MethodPost, base+"?secretId=conf-secret",
				`{"replication":{"automatic":{}}}`)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "projects/"+gcpProject+"/secrets/conf-secret")
		}},
		{name: "get-secret", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, base+"/conf-secret", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-secret")
		}},
		{name: "list-secrets", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, base, nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-secret")
		}},
		{name: "delete-secret", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, base+"/conf-secret", nil, nil)
			wantStatus(t, code, body, http.StatusOK, http.StatusNoContent)
		}},
	}}
}

func gcpRun() serviceCase {
	base := "/gcp/v2/projects/" + gcpProject + "/locations/us-central1/services"
	return serviceCase{provider: "gcp", service: "run", ops: []smokeOp{
		{name: "create-service", run: func(t *testing.T, c *client) {
			code, body := c.jsonReq(t, http.MethodPost, base+"?serviceId=conf-svc",
				`{"template":{"containers":[{"image":"us-docker.pkg.dev/x/y/z:latest"}]}}`)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, ".run.app")
		}},
		{name: "get-service", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, base+"/conf-svc", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-svc")
		}},
		{name: "list-services", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, base, nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-svc")
		}},
		{name: "delete-service", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, base+"/conf-svc", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
		}},
	}}
}

func gcpSQL() serviceCase {
	base := "/gcp/sql/v1beta4/projects/" + gcpProject + "/instances"
	return serviceCase{provider: "gcp", service: "sql", ops: []smokeOp{
		{name: "create-instance", run: func(t *testing.T, c *client) {
			code, body := c.jsonReq(t, http.MethodPost, base,
				`{"name":"conf-db","databaseVersion":"POSTGRES_16","region":"us-central1","settings":{"tier":"db-f1-micro"}}`)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-db", "sql#instance")
		}},
		{name: "get-instance", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, base+"/conf-db", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-db")
		}},
		{name: "list-instances", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, base, nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-db")
		}},
		{name: "delete-instance", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, base+"/conf-db", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "docker-backed-instance", needsDocker: true, run: func(t *testing.T, c *client) {
			// Real postgres container path: instance must not be simulated.
			code, body := c.jsonReq(t, http.MethodPost, base,
				`{"name":"conf-db-docker","databaseVersion":"POSTGRES_16","region":"us-central1"}`)
			wantStatus(t, code, body, http.StatusOK)
			defer c.do(t, http.MethodDelete, base+"/conf-db-docker", nil, nil) //nolint:errcheck
			code, body = c.do(t, http.MethodGet, base+"/conf-db-docker", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			if strings.Contains(string(body), `"simulated":true`) {
				t.Fatalf("instance unexpectedly simulated with Docker available: %s", truncate(body))
			}
		}},
	}}
}

func gcpGKE() serviceCase {
	base := "/gcp/v1/projects/" + gcpProject + "/locations/us-central1/clusters"
	return serviceCase{provider: "gcp", service: "gke", ops: []smokeOp{
		{name: "create-cluster", run: func(t *testing.T, c *client) {
			code, body := c.jsonReq(t, http.MethodPost, base,
				`{"cluster":{"name":"conf-cluster","initialNodeCount":1}}`)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-cluster", "RUNNING")
		}},
		{name: "get-cluster", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, base+"/conf-cluster", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-cluster")
		}},
		{name: "list-clusters", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, base, nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, "conf-cluster")
		}},
		{name: "delete-cluster", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, base+"/conf-cluster", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
		}},
		{name: "docker-backed-cluster", needsDocker: true, run: func(t *testing.T, c *client) {
			const cluster = "conf-cluster-docker"
			code, body := c.jsonReq(t, http.MethodPost, base,
				`{"cluster":{"name":"`+cluster+`","initialNodeCount":1}}`)
			wantStatus(t, code, body, http.StatusOK)
			defer c.do(t, http.MethodDelete, base+"/"+cluster, nil, nil) //nolint:errcheck
			resourceName := "projects/" + gcpProject + "/locations/us-central1/clusters/" + cluster
			assertResourceSimulated(t, c, "gcp", "gke", resourceName, false)
			assertResourceDockerHealthy(t, c, "gcp", "gke", resourceName)
		}},
	}}
}

func gcpStorage() serviceCase {
	const bucket = "conf-gcs-bucket"
	return serviceCase{provider: "gcp", service: "storage", ops: []smokeOp{
		{name: "create-bucket", run: func(t *testing.T, c *client) {
			code, body := c.jsonReq(t, http.MethodPost, "/gcp/storage/v1/b?project="+gcpProject,
				`{"name":"`+bucket+`","location":"us-east1"}`)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"name":"`+bucket+`"`, "storage#bucket")
		}},
		{name: "list-buckets", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, "/gcp/storage/v1/b?project="+gcpProject, nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, bucket)
		}},
		{name: "upload-object", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodPost,
				"/gcp/upload/storage/v1/b/"+bucket+"/o?uploadType=media&name=hello.txt",
				map[string]string{"Content-Type": "text/plain"}, []byte("hello gcs"))
			wantStatus(t, code, body, http.StatusOK)
			wantContains(t, body, `"name":"hello.txt"`)
		}},
		{name: "download-object", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodGet, "/gcp/storage/v1/b/"+bucket+"/o/hello.txt?alt=media", nil, nil)
			wantStatus(t, code, body, http.StatusOK)
			if string(body) != "hello gcs" {
				t.Fatalf("object body: %q", body)
			}
		}},
		{name: "delete-object", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, "/gcp/storage/v1/b/"+bucket+"/o/hello.txt", nil, nil)
			wantStatus(t, code, body, http.StatusNoContent)
		}},
		{name: "delete-bucket", run: func(t *testing.T, c *client) {
			code, body := c.do(t, http.MethodDelete, "/gcp/storage/v1/b/"+bucket, nil, nil)
			wantStatus(t, code, body, http.StatusNoContent)
		}},
	}}
}

// ---- shared op helpers ----

// lambdaZipB64 builds a tiny in-memory zip payload (one python handler) and
// returns it base64-encoded for CreateFunction.
func lambdaZipB64(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create("handler.py")
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	if _, err := f.Write([]byte("def handler(event, context):\n    return {'ok': True}\n")); err != nil {
		t.Fatalf("zip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// assertResourceSimulated checks the resource registry (admin API) for the
// "simulated" attribute of the named resource.
func assertResourceSimulated(t *testing.T, c *client, provider, service, name string, want bool) {
	t.Helper()
	attrs := resourceAttributes(t, c, provider, service, name)
	value := resourceAttribute(attrs, "simulated")
	got, ok := value.(bool)
	if !ok || got != want {
		t.Fatalf("%s/%s resource %q simulated = %#v, want %t; attributes: %#v",
			provider, service, name, value, want, attrs)
	}
}

func resourceAttributes(t *testing.T, c *client, provider, service, name string) map[string]any {
	t.Helper()
	code, body := c.do(t, http.MethodGet,
		"/api/v1/resources?provider="+provider+"&service="+service+"&q="+url.QueryEscape(name), nil, nil)
	wantStatus(t, code, body, http.StatusOK)
	var resp struct {
		Resources []struct {
			Name       string `json:"name"`
			Attributes string `json:"attributes"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode resources: %v; body: %s", err, truncate(body))
	}
	for _, r := range resp.Resources {
		if r.Name != name {
			continue
		}
		attrs := map[string]any{}
		if err := json.Unmarshal([]byte(r.Attributes), &attrs); err != nil {
			t.Fatalf("decode %s/%s resource %q attributes: %v; attributes: %s",
				provider, service, name, err, r.Attributes)
		}
		return attrs
	}
	t.Fatalf("no %s/%s resource %q: %s", provider, service, name, truncate(body))
	return nil
}

func assertResourceDockerHealthy(t *testing.T, c *client, provider, service, name string) {
	t.Helper()
	attrs := resourceAttributes(t, c, provider, service, name)
	id, _ := resourceAttribute(attrs, "containerId").(string)
	if id == "" {
		t.Fatalf("%s/%s resource %q has no containerId: %#v", provider, service, name, attrs)
	}
	docker := dockerx.Detect()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := docker.WaitHealthy(ctx, id); err != nil {
		t.Fatalf("%s/%s resource %q published an unhealthy Docker backend: %v",
			provider, service, name, err)
	}
}

func resourceAttribute(attrs map[string]any, key string) any {
	if value, ok := attrs[key]; ok {
		return value
	}
	if props, ok := attrs["properties"].(map[string]any); ok {
		return props[key]
	}
	return nil
}

// matrix returns the full smoke matrix: 63 AWS + 7 Azure + 7 GCP services,
// matching the registrations in internal/{aws,azure,gcp}/services.go.
func matrix() []serviceCase {
	services := []serviceCase{
		// AWS (internal/aws/services.go)
		awsS3(), awsSQS(), awsSNS(), awsDynamoDB(), awsLambda(), awsIAM(),
		awsSTS(), awsEC2(), awsECS(), awsEKS(), awsRDS(), awsSecretsManager(),
		awsLogs(), awsWAFv2(), awsECR(), awsKMS(), awsSSM(), awsEventBridge(),
		awsKinesis(), awsCloudWatch(), awsStepFunctions(),
		awsAPIGateway(), awsAPIGatewayV2(), awsELBv2(), awsRoute53(),
		awsCloudFront(), awsACM(), awsAutoScaling(), awsCloudFormation(),
		awsDynamoDBStreams(), awsFirehose(), awsSES(), awsSESV2(), awsKafka(),
		awsGlue(), awsAthena(), awsEBS(), awsEFS(), awsEMR(), awsElastiCache(),
		awsOpenSearch(),
	}
	services = append(services, awsReleaseConformanceServices()...)
	services = append(services,
		// Azure (internal/azure/services.go)
		azureResourceGroups(), azureKeyVault(), azureNetwork(),
		azureContainerRegistry(), azureFunctions(), azureAKS(), azureBlob(),
		// GCP (internal/gcp/services.go)
		gcpPubSub(), gcpFirestore(), gcpSecretManager(), gcpRun(), gcpSQL(),
		gcpGKE(), gcpStorage(),
	)
	return services
}
