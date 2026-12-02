package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pubsubv1 "google.golang.org/genproto/googleapis/pubsub/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/nimbus-all-cloud/emulator/pkg/app"
	"github.com/nimbus-all-cloud/emulator/pkg/auth"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
	"github.com/nimbus-all-cloud/emulator/pkg/workspaces"
)

type workspaceTestApp struct {
	app    *app.App
	base   string
	client *http.Client
	log    *slog.Logger
}

func bootWorkspaceTestApp(t *testing.T) *workspaceTestApp {
	t.Helper()
	t.Setenv("NIMBUS_AUTH", "1")
	t.Setenv("NIMBUS_ADMIN_PASSWORD", "workspace-test-admin-password")

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dbConfig := db.Config{SQLitePath: filepath.Join(t.TempDir(), "nimbus.db")}
	if postgresURL := strings.TrimSpace(os.Getenv("NIMBUS_TEST_POSTGRES_APP_URL")); postgresURL != "" {
		dbConfig = db.Config{DatabaseURL: postgresURL}
	}
	a, err := app.New(app.Options{
		Gateway: gateway.Config{
			Port:          fmt.Sprintf("%d", listener.Addr().(*net.TCPAddr).Port),
			DefaultRegion: "us-east-1",
		},
		DB:     dbConfig,
		Logger: logger,
	})
	if err != nil {
		listener.Close()
		t.Fatalf("app.New: %v", err)
	}
	go func() { _ = a.ListenAndServe(listener) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = a.Shutdown(ctx)
	})

	out := &workspaceTestApp{
		app:    a,
		base:   "http://" + listener.Addr().String(),
		client: &http.Client{Timeout: 10 * time.Second},
		log:    logger,
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		res, reqErr := out.client.Get(out.base + "/api/v1/health")
		if reqErr == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return out
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("app did not become healthy")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (a *workspaceTestApp) request(t *testing.T, token, workspace, method, path string, body []byte, headers map[string]string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, a.base+path, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if token != "" {
		req.Header.Set(workspacectx.TokenHeader, token)
		// Admin endpoints use Bearer while provider endpoints use the dedicated
		// token header so SDK Authorization/SigV4 values remain untouched.
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if workspace != "" {
		req.Header.Set(workspacectx.Header, workspace)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	res, err := a.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read %s %s response: %v", method, path, err)
	}
	return res.StatusCode, raw
}

func requireStatus(t *testing.T, got int, body []byte, want int, operation string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: status %d, want %d; body=%s", operation, got, want, body)
	}
}

func countWorkspaceRows(t *testing.T, st *db.Store, table, workspace string) int {
	t.Helper()
	var count int
	if err := st.DB().QueryRow(st.Rebind(`SELECT COUNT(*) FROM `+table+` WHERE workspace = ?`), workspace).Scan(&count); err != nil {
		t.Fatalf("count %s rows for %s: %v", table, workspace, err)
	}
	return count
}

func TestWorkspaceIsolationClockAndDeletion(t *testing.T) {
	testApp := bootWorkspaceTestApp(t)
	st := testApp.app.Store()
	manager := workspaces.New(st)
	authService := auth.NewService(st, testApp.log)
	if _, err := authService.CreateUser("test", "Isolation Test", auth.RoleDeveloper, "test-password", ""); err != nil {
		t.Fatalf("create developer token owner: %v", err)
	}
	if _, err := authService.CreateUser("viewer", "Isolation Viewer", auth.RoleViewer, "viewer-password", ""); err != nil {
		t.Fatalf("create viewer token owner: %v", err)
	}

	for _, name := range []string{"team-a", "team-b"} {
		if _, err := manager.Create(name, strings.ToUpper(name), "isolation test", ""); err != nil {
			t.Fatalf("create workspace %s: %v", name, err)
		}
	}
	_, tokenA, err := authService.CreateToken("team-a-test", auth.RoleDeveloper, "team-a", "test", time.Hour)
	if err != nil {
		t.Fatalf("create team-a token: %v", err)
	}
	_, tokenB, err := authService.CreateToken("team-b-test", auth.RoleDeveloper, "team-b", "test", time.Hour)
	if err != nil {
		t.Fatalf("create team-b token: %v", err)
	}
	_, viewerToken, err := authService.CreateToken("team-a-viewer", auth.RoleViewer, "team-a", "viewer", time.Hour)
	if err != nil {
		t.Fatalf("create team-a viewer token: %v", err)
	}
	grpcConn, err := grpc.NewClient("passthrough:///"+strings.TrimPrefix(testApp.base, "http://"),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial Nimbus gRPC: %v", err)
	}
	t.Cleanup(func() { _ = grpcConn.Close() })
	publisher := pubsubv1.NewPublisherClient(grpcConn)
	grpcContext := func(token, workspace string) context.Context {
		return metadata.NewOutgoingContext(context.Background(), metadata.Pairs(
			strings.ToLower(workspacectx.TokenHeader), token,
			strings.ToLower(workspacectx.Header), workspace,
			strings.ToLower(workspacectx.SessionHeader), "workspace-isolation-test",
		))
	}
	if _, err := publisher.CreateTopic(context.Background(), &pubsubv1.Topic{Name: "projects/shared/topics/denied"}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("anonymous gRPC CreateTopic: got %v, want Unauthenticated", err)
	}

	workspacesUnderTest := []struct {
		name        string
		token       string
		frozenAt    string
		objectValue string
	}{
		{name: "team-a", token: tokenA, frozenAt: "2001-02-03T04:05:06Z", objectValue: "from team a"},
		{name: "team-b", token: tokenB, frozenAt: "2032-03-04T05:06:07Z", objectValue: "from team b"},
	}

	for _, workspace := range workspacesUnderTest {
		clockBody, _ := json.Marshal(map[string]any{"frozen": true, "time": workspace.frozenAt, "rate": 1})
		status, raw := testApp.request(t, workspace.token, workspace.name, http.MethodPost,
			"/api/v1/chaos/clock", clockBody, map[string]string{"Content-Type": "application/json"})
		requireStatus(t, status, raw, http.StatusOK, workspace.name+" freeze clock")

		status, raw = testApp.request(t, workspace.token, workspace.name, http.MethodPut,
			"/aws/shared-bucket", nil, map[string]string{
				"Authorization": "AWS4-HMAC-SHA256 Credential=nimbus/20260826/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=00",
			})
		requireStatus(t, status, raw, http.StatusOK, workspace.name+" create S3 bucket")
		status, raw = testApp.request(t, workspace.token, workspace.name, http.MethodPut,
			"/aws/shared-bucket/shared.txt", []byte(workspace.objectValue), map[string]string{
				"Authorization": "AWS4-HMAC-SHA256 Credential=nimbus/20260826/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=00",
			})
		requireStatus(t, status, raw, http.StatusOK, workspace.name+" put S3 object")

		status, raw = testApp.request(t, workspace.token, workspace.name, http.MethodPut,
			"/azure/shared-container?restype=container", nil, nil)
		requireStatus(t, status, raw, http.StatusCreated, workspace.name+" create Azure container")
		status, raw = testApp.request(t, workspace.token, workspace.name, http.MethodPut,
			"/azure/shared-container/shared.txt", []byte(workspace.objectValue), map[string]string{"x-ms-blob-type": "BlockBlob"})
		requireStatus(t, status, raw, http.StatusCreated, workspace.name+" put Azure blob")

		status, raw = testApp.request(t, workspace.token, workspace.name, http.MethodPost,
			"/gcp/storage/v1/b?project=shared-project", []byte(`{"name":"shared-bucket","location":"us-east1"}`),
			map[string]string{"Content-Type": "application/json"})
		requireStatus(t, status, raw, http.StatusOK, workspace.name+" create GCS bucket")
		status, raw = testApp.request(t, workspace.token, workspace.name, http.MethodPost,
			"/gcp/upload/storage/v1/b/shared-bucket/o?uploadType=media&name=shared.txt", []byte(workspace.objectValue),
			map[string]string{"Content-Type": "text/plain"})
		requireStatus(t, status, raw, http.StatusOK, workspace.name+" put GCS object")

		if _, err := publisher.CreateTopic(grpcContext(workspace.token, workspace.name), &pubsubv1.Topic{
			Name: "projects/shared/topics/shared-topic", Labels: map[string]string{"owner": workspace.name},
		}); err != nil {
			t.Fatalf("%s create gRPC Pub/Sub topic: %v", workspace.name, err)
		}
	}

	for _, workspace := range workspacesUnderTest {
		checks := []struct {
			path string
			want string
		}{
			{path: "/aws/shared-bucket/shared.txt", want: workspace.objectValue},
			{path: "/azure/shared-container/shared.txt", want: workspace.objectValue},
			{path: "/gcp/storage/v1/b/shared-bucket/o/shared.txt?alt=media", want: workspace.objectValue},
		}
		for _, check := range checks {
			status, raw := testApp.request(t, workspace.token, workspace.name, http.MethodGet, check.path, nil, nil)
			requireStatus(t, status, raw, http.StatusOK, workspace.name+" read "+check.path)
			if string(raw) != check.want {
				t.Fatalf("%s read %s: got %q, want %q", workspace.name, check.path, raw, check.want)
			}
		}

		status, raw := testApp.request(t, workspace.token, workspace.name, http.MethodGet, "/api/v1/resources", nil, nil)
		requireStatus(t, status, raw, http.StatusOK, workspace.name+" list resources")
		var envelope struct {
			Resources []db.Resource `json:"resources"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			t.Fatalf("decode %s resources: %v", workspace.name, err)
		}
		if len(envelope.Resources) != 4 {
			t.Fatalf("%s resources: got %d, want four isolated resources: %s", workspace.name, len(envelope.Resources), raw)
		}
		for _, resource := range envelope.Resources {
			if resource.Workspace != workspace.name {
				t.Fatalf("%s received cross-workspace resource %+v", workspace.name, resource)
			}
			if !strings.HasPrefix(resource.CreatedAt, workspace.frozenAt[:10]) {
				t.Fatalf("%s resource timestamp %q does not use frozen clock %s", workspace.name, resource.CreatedAt, workspace.frozenAt)
			}
		}
		topic, err := publisher.GetTopic(grpcContext(workspace.token, workspace.name), &pubsubv1.GetTopicRequest{
			Topic: "projects/shared/topics/shared-topic",
		})
		if err != nil {
			t.Fatalf("%s get gRPC Pub/Sub topic: %v", workspace.name, err)
		}
		if topic.GetLabels()["owner"] != workspace.name {
			t.Fatalf("%s received cross-workspace gRPC topic: %v", workspace.name, topic)
		}
	}
	if _, err := publisher.CreateTopic(grpcContext(viewerToken, "team-a"), &pubsubv1.Topic{
		Name: "projects/shared/topics/viewer-denied",
	}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("viewer gRPC mutation: got %v, want PermissionDenied", err)
	}
	if _, err := publisher.GetTopic(grpcContext(viewerToken, "team-a"), &pubsubv1.GetTopicRequest{
		Topic: "projects/shared/topics/shared-topic",
	}); err != nil {
		t.Fatalf("viewer gRPC read should succeed: %v", err)
	}
	if _, err := publisher.GetTopic(grpcContext(tokenA, "team-b"), &pubsubv1.GetTopicRequest{
		Topic: "projects/shared/topics/shared-topic",
	}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("workspace-mismatched gRPC token: got %v, want PermissionDenied", err)
	}

	// Request and audit timestamps are operational evidence and deliberately
	// remain on wall time even while emulated resource clocks are frozen.
	var auditTimestamp string
	if err := st.DB().QueryRow(st.Rebind(
		`SELECT ts FROM audit_logs WHERE workspace = ? ORDER BY id DESC LIMIT 1`), "team-a").Scan(&auditTimestamp); err != nil {
		t.Fatalf("read team-a audit timestamp: %v", err)
	}
	if strings.HasPrefix(auditTimestamp, "2001-") {
		t.Fatalf("audit timestamp incorrectly used emulated clock: %s", auditTimestamp)
	}

	// Requests rejected by auth never reach the regular gateway/admin audit
	// middleware, so the auth boundary must record those denied mutations
	// itself without capturing sensitive request bodies.
	status, raw := testApp.request(t, "", "team-a", http.MethodPut, "/aws/denied-bucket",
		[]byte("must-not-appear-in-audit"), map[string]string{
			"Authorization": "AWS4-HMAC-SHA256 Credential=nimbus/20260826/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=00",
		})
	requireStatus(t, status, raw, http.StatusUnauthorized, "anonymous denied provider mutation")
	status, raw = testApp.request(t, viewerToken, "team-a", http.MethodPut, "/aws/denied-bucket", nil,
		map[string]string{
			"Authorization": "AWS4-HMAC-SHA256 Credential=nimbus/20260826/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=00",
		})
	requireStatus(t, status, raw, http.StatusForbidden, "viewer denied provider mutation")
	status, raw = testApp.request(t, viewerToken, "team-a", http.MethodPost,
		"/api/v1/services/aws/s3/toggle", []byte(`{"secret":"must-not-appear-in-audit"}`),
		map[string]string{"Content-Type": "application/json"})
	requireStatus(t, status, raw, http.StatusForbidden, "viewer denied admin mutation")
	rows, err := st.DB().Query(st.Rebind(
		`SELECT status, detail FROM audit_logs WHERE workspace = ? AND status IN (401,403) ORDER BY id`), "team-a")
	if err != nil {
		t.Fatalf("query denied audits: %v", err)
	}
	deniedCount := 0
	for rows.Next() {
		var deniedStatus int
		var detail string
		if err := rows.Scan(&deniedStatus, &detail); err != nil {
			rows.Close()
			t.Fatalf("scan denied audit: %v", err)
		}
		deniedCount++
		if strings.Contains(detail, "must-not-appear-in-audit") {
			rows.Close()
			t.Fatalf("denied audit captured sensitive request body: %q", detail)
		}
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("close denied audit rows: %v", err)
	}
	if deniedCount < 3 {
		t.Fatalf("denied mutation audits: got %d, want at least 3", deniedCount)
	}

	if err := manager.Delete("team-a"); err != nil {
		t.Fatalf("delete team-a: %v", err)
	}
	if exists, err := manager.Exists("team-a"); err != nil || exists {
		t.Fatalf("team-a still exists after delete: exists=%v err=%v", exists, err)
	}
	for _, table := range []string{
		"resources", "api_requests", "audit_logs", "auth_tokens", "chaos_clock", "cluster_events", "test_sessions",
		"aws_s3_buckets", "aws_s3_objects", "azure_blob_containers", "azure_blobs",
		"gcp_gcs_buckets", "gcp_gcs_objects", "gcp_pubsub_topics",
	} {
		if count := countWorkspaceRows(t, st, table, "team-a"); count != 0 {
			t.Fatalf("workspace deletion left %d team-a rows in %s", count, table)
		}
	}
	for _, table := range []string{
		"resources", "auth_tokens", "chaos_clock", "cluster_events", "aws_s3_buckets", "azure_blob_containers", "gcp_gcs_buckets", "gcp_pubsub_topics",
	} {
		if count := countWorkspaceRows(t, st, table, "team-b"); count == 0 {
			t.Fatalf("workspace deletion removed team-b rows from %s", table)
		}
	}

	status, raw = testApp.request(t, tokenA, "team-a", http.MethodGet, "/aws/shared-bucket/shared.txt", nil, nil)
	requireStatus(t, status, raw, http.StatusUnauthorized, "deleted workspace token")
	teamAContext := workspacectx.With(context.Background(), "team-a")
	if st.Now(teamAContext).Year() < time.Now().Year()-1 {
		t.Fatalf("deleted workspace retained its frozen clock: %s", st.Now(teamAContext))
	}
	status, raw = testApp.request(t, tokenB, "team-b", http.MethodGet, "/aws/shared-bucket/shared.txt", nil, nil)
	requireStatus(t, status, raw, http.StatusOK, "surviving workspace S3 object")
	if string(raw) != "from team b" {
		t.Fatalf("surviving workspace object changed: %q", raw)
	}
}
