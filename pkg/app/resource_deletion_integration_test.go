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
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"

	"github.com/nimbus-all-cloud/emulator/pkg/app"
	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/dockerx"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
)

type deletionTestApp struct {
	app    *app.App
	base   string
	client *http.Client
}

func bootDeletionTestApp(t *testing.T, forceSimulated bool) *deletionTestApp {
	t.Helper()
	t.Setenv("NIMBUS_AUTH", "")
	t.Setenv("NIMBUS_AUTH_PROVIDER", "")
	if forceSimulated {
		t.Setenv("DOCKER_HOST", "unix:///nimbus-test-no-docker.sock")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	a, err := app.New(app.Options{
		Gateway: gateway.Config{Port: fmt.Sprint(listener.Addr().(*net.TCPAddr).Port), DefaultRegion: "us-east-1"},
		DB:      db.Config{SQLitePath: filepath.Join(t.TempDir(), "nimbus.db")},
		Logger:  logger,
	})
	if err != nil {
		listener.Close()
		t.Fatalf("app.New: %v", err)
	}
	go func() { _ = a.ListenAndServe(listener) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = a.Shutdown(ctx)
	})
	out := &deletionTestApp{
		app:    a,
		base:   "http://" + listener.Addr().String(),
		client: &http.Client{Timeout: 3 * time.Minute},
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		res, requestErr := out.client.Get(out.base + "/api/v1/health")
		if requestErr == nil {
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

func (a *deletionTestApp) request(t *testing.T, method, path string, body []byte, headers map[string]string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, a.base+path, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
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

func requireDeletionStatus(t *testing.T, operation string, got int, body []byte, want int) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: status=%d want=%d body=%s", operation, got, want, body)
	}
}

func createDeletionClusters(t *testing.T, testApp *deletionTestApp, suffix string) map[string]string {
	t.Helper()
	eksName := "admin-delete-eks-" + suffix
	aksName := "admin-delete-aks-" + suffix
	gkeID := "admin-delete-gke-" + suffix
	awsHeaders := map[string]string{
		"Authorization": "AWS4-HMAC-SHA256 Credential=nimbus/20260831/us-east-1/eks/aws4_request, SignedHeaders=host, Signature=00",
		"Content-Type":  "application/json",
	}
	eksBody, _ := json.Marshal(map[string]any{
		"name":    eksName,
		"roleArn": "arn:aws:iam::000000000000:role/nimbus-eks",
	})
	status, raw := testApp.request(t, http.MethodPost, "/aws/clusters", eksBody, awsHeaders)
	requireDeletionStatus(t, "create EKS", status, raw, http.StatusOK)
	status, raw = testApp.request(t, http.MethodPost, "/aws/clusters/"+eksName+"/node-groups", []byte(`{
		"nodegroupName":"workers",
		"subnets":["subnet-local"],
		"nodeRole":"arn:aws:iam::000000000000:role/nimbus-workers"
	}`), awsHeaders)
	requireDeletionStatus(t, "create EKS node group", status, raw, http.StatusOK)
	rdsName := "admin-delete-rds-" + suffix
	status, raw = testApp.request(t, http.MethodPost, "/aws/",
		[]byte("Action=CreateDBInstance&DBInstanceIdentifier="+rdsName+"&Engine=postgres&MasterUserPassword=nimbus"),
		map[string]string{
			"Authorization": "AWS4-HMAC-SHA256 Credential=nimbus/20260831/us-east-1/rds/aws4_request, SignedHeaders=host, Signature=00",
			"Content-Type":  "application/x-www-form-urlencoded",
		})
	requireDeletionStatus(t, "create RDS", status, raw, http.StatusOK)

	status, raw = testApp.request(t, http.MethodPut,
		"/azure/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/admin-delete/providers/Microsoft.ContainerService/managedClusters/"+aksName+"?api-version=2024-01-01",
		[]byte(fmt.Sprintf(`{"location":"eastus","properties":{"dnsPrefix":%q}}`, aksName)),
		map[string]string{"Content-Type": "application/json"})
	requireDeletionStatus(t, "create AKS", status, raw, http.StatusCreated)
	functionName := "admin-delete-function-" + suffix
	status, raw = testApp.request(t, http.MethodPut,
		"/azure/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/admin-delete/providers/Microsoft.Web/sites/"+functionName+"?api-version=2024-01-01",
		[]byte(`{"location":"eastus","properties":{}}`),
		map[string]string{"Content-Type": "application/json"})
	requireDeletionStatus(t, "create Function App", status, raw, http.StatusCreated)

	status, raw = testApp.request(t, http.MethodPost,
		"/gcp/v1/projects/nimbus-project/locations/us-central1/clusters",
		[]byte(fmt.Sprintf(`{"cluster":{"name":%q}}`, gkeID)),
		map[string]string{"Content-Type": "application/json"})
	requireDeletionStatus(t, "create GKE", status, raw, http.StatusOK)
	sqlName := "admin-delete-sql-" + suffix
	status, raw = testApp.request(t, http.MethodPost,
		"/gcp/sql/v1beta4/projects/nimbus-project/instances",
		[]byte(fmt.Sprintf(`{"name":%q,"region":"us-central1","databaseVersion":"POSTGRES_16"}`, sqlName)),
		map[string]string{"Content-Type": "application/json"})
	requireDeletionStatus(t, "create Cloud SQL", status, raw, http.StatusOK)

	ids := map[string]string{
		"eks":       "aws/eks/cluster/" + eksName,
		"rds":       "aws/rds/db_instance/" + rdsName,
		"aks":       "azure/aks/aks_cluster/" + aksName,
		"functions": "azure/functions/function_app/" + functionName,
		"gke":       "gcp/gke/gke_cluster/projects/nimbus-project/locations/us-central1/clusters/" + gkeID,
		"sql":       "gcp/sql/sql_instance/" + sqlName,
	}
	return ids
}

func deleteClustersThroughAdmin(t *testing.T, testApp *deletionTestApp, ids map[string]string) {
	t.Helper()
	status, raw := testApp.request(t, http.MethodDelete, "/api/v1/resources/"+ids["eks"], nil, nil)
	requireDeletionStatus(t, "single-delete EKS", status, raw, http.StatusOK)

	payload, err := json.Marshal(map[string]any{"ids": []string{
		ids["rds"], ids["aks"], ids["functions"], ids["gke"], ids["sql"],
	}})
	if err != nil {
		t.Fatal(err)
	}
	status, raw = testApp.request(t, http.MethodDelete, "/api/v1/resources", payload,
		map[string]string{"Content-Type": "application/json"})
	requireDeletionStatus(t, "bulk-delete AKS/GKE", status, raw, http.StatusOK)
	var result struct {
		Deleted []string `json:"deleted"`
		Failed  []any    `json:"failed"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode bulk-delete response: %v: %s", err, raw)
	}
	if len(result.Deleted) != 5 || len(result.Failed) != 0 {
		t.Fatalf("bulk-delete response: %s", raw)
	}
}

func assertDeletionStateCleared(t *testing.T, testApp *deletionTestApp) {
	t.Helper()
	resources, err := testApp.app.Store().ListResources("", "")
	if err != nil {
		t.Fatalf("list resources: %v", err)
	}
	for _, resource := range resources {
		if resource.Service == "eks" || resource.Service == "rds" || resource.Service == "aks" ||
			resource.Service == "functions" || resource.Service == "gke" || resource.Service == "sql" {
			t.Fatalf("Docker-backed resource remains after admin delete: %+v", resource)
		}
	}
	for _, table := range []string{
		"aws_rds_instances", "azure_aks_clusters", "azure_function_apps", "gcp_gke_clusters", "gcp_sql_instances",
	} {
		var count int
		if err := testApp.app.Store().DB().QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Fatalf("%s has %d rows after admin delete", table, count)
		}
	}
}

func createDeletionTableBackedResources(t *testing.T, testApp *deletionTestApp) []string {
	t.Helper()
	const (
		s3Bucket       = "admin-delete-s3"
		azureContainer = "admin-delete-blob"
		gcsBucket      = "admin-delete-gcs"
		pubsubTopic    = "projects/nimbus-project/topics/admin-delete-topic"
		pubsubSub      = "projects/nimbus-project/subscriptions/admin-delete-sub"
		// Firestore collection registry names preserve the empty root parent
		// between the database and collection segments.
		firestorePath = "nimbus-project/(default)//admin-delete-docs"
	)
	awsHeaders := map[string]string{
		"Authorization": "AWS4-HMAC-SHA256 Credential=nimbus/20260901/us-east-1/s3/aws4_request, SignedHeaders=host, Signature=00",
	}
	status, raw := testApp.request(t, http.MethodPut, "/aws/"+s3Bucket, nil, awsHeaders)
	requireDeletionStatus(t, "create S3 bucket", status, raw, http.StatusOK)
	status, raw = testApp.request(t, http.MethodPut, "/aws/"+s3Bucket+"/nested.txt", []byte("nested S3 object"), awsHeaders)
	requireDeletionStatus(t, "create S3 object", status, raw, http.StatusOK)

	status, raw = testApp.request(t, http.MethodPut, "/azure/"+azureContainer+"?restype=container", nil, nil)
	requireDeletionStatus(t, "create Azure blob container", status, raw, http.StatusCreated)
	status, raw = testApp.request(t, http.MethodPut, "/azure/"+azureContainer+"/nested.txt", []byte("nested Azure blob"),
		map[string]string{"x-ms-blob-type": "BlockBlob"})
	requireDeletionStatus(t, "create Azure blob", status, raw, http.StatusCreated)

	status, raw = testApp.request(t, http.MethodPost, "/gcp/storage/v1/b?project=nimbus-project",
		[]byte(`{"name":"`+gcsBucket+`","location":"us-central1"}`),
		map[string]string{"Content-Type": "application/json"})
	requireDeletionStatus(t, "create GCS bucket", status, raw, http.StatusOK)
	status, raw = testApp.request(t, http.MethodPost,
		"/gcp/upload/storage/v1/b/"+gcsBucket+"/o?uploadType=media&name=nested.txt", []byte("nested GCS object"),
		map[string]string{"Content-Type": "text/plain"})
	requireDeletionStatus(t, "create GCS object", status, raw, http.StatusOK)

	status, raw = testApp.request(t, http.MethodPut, "/gcp/v1/"+pubsubTopic,
		[]byte(`{"labels":{"suite":"resource-deletion"}}`), map[string]string{"Content-Type": "application/json"})
	requireDeletionStatus(t, "create Pub/Sub topic", status, raw, http.StatusOK)
	status, raw = testApp.request(t, http.MethodPut, "/gcp/v1/"+pubsubSub,
		[]byte(`{"topic":"`+pubsubTopic+`","ackDeadlineSeconds":10}`), map[string]string{"Content-Type": "application/json"})
	requireDeletionStatus(t, "create Pub/Sub subscription", status, raw, http.StatusOK)
	status, raw = testApp.request(t, http.MethodPost, "/gcp/v1/"+pubsubTopic+":publish",
		[]byte(`{"messages":[{"data":"bmVzdGVkIFB1Yi9TdWIgbWVzc2FnZQ=="}]}`),
		map[string]string{"Content-Type": "application/json"})
	requireDeletionStatus(t, "publish Pub/Sub message", status, raw, http.StatusOK)

	status, raw = testApp.request(t, http.MethodPost,
		"/gcp/v1/projects/nimbus-project/databases/(default)/documents/admin-delete-docs?documentId=nested",
		[]byte(`{"fields":{"name":{"stringValue":"nested Firestore document"}}}`),
		map[string]string{"Content-Type": "application/json"})
	requireDeletionStatus(t, "create Firestore document", status, raw, http.StatusOK)

	// Exercise child tables that normal single-part uploads do not populate.
	store := testApp.app.Store()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	statements := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO aws_s3_uploads(workspace,upload_id,bucket,key,content_type,metadata,created_at) VALUES(?,?,?,?,?,?,?)`,
			[]any{"default", "admin-delete-upload", s3Bucket, "multipart.txt", "text/plain", `{}`, now}},
		{`INSERT INTO aws_s3_parts(workspace,upload_id,part_number,data,etag,size) VALUES(?,?,?,?,?,?)`,
			[]any{"default", "admin-delete-upload", 1, []byte("part"), "part-etag", 4}},
		{`INSERT INTO azure_blob_blocks(workspace,container,blob,block_id,content,created_at) VALUES(?,?,?,?,?,?)`,
			[]any{"default", azureContainer, "multipart.txt", "block-1", []byte("block"), now}},
	}
	for _, statement := range statements {
		if _, err := store.DB().Exec(store.Rebind(statement.query), statement.args...); err != nil {
			t.Fatalf("seed nested deletion state: %v", err)
		}
	}

	return []string{
		"aws/s3/bucket/" + s3Bucket,
		"azure/blob/container/" + azureContainer,
		"gcp/storage/bucket/" + gcsBucket,
		"gcp/pubsub/topic/" + pubsubTopic,
		"gcp/firestore/collection/" + firestorePath,
	}
}

func TestAdminBulkDeletionCleansProviderOwnedState(t *testing.T) {
	testApp := bootDeletionTestApp(t, true)
	ids := createDeletionTableBackedResources(t, testApp)
	payload, err := json.Marshal(map[string]any{"ids": ids})
	if err != nil {
		t.Fatal(err)
	}
	status, raw := testApp.request(t, http.MethodDelete, "/api/v1/resources", payload,
		map[string]string{"Content-Type": "application/json"})
	requireDeletionStatus(t, "bulk-delete table-backed resources", status, raw, http.StatusOK)
	var result struct {
		Deleted []string `json:"deleted"`
		Failed  []any    `json:"failed"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatalf("decode table-backed bulk-delete response: %v: %s", err, raw)
	}
	if len(result.Deleted) != len(ids) || len(result.Failed) != 0 {
		t.Fatalf("table-backed bulk-delete response: %s", raw)
	}

	for _, table := range []string{
		"resources", "resource_links",
		"aws_s3_buckets", "aws_s3_objects", "aws_s3_uploads", "aws_s3_parts",
		"azure_blob_containers", "azure_blobs", "azure_blob_blocks",
		"gcp_gcs_buckets", "gcp_gcs_objects",
		"gcp_pubsub_topics", "gcp_pubsub_subscriptions", "gcp_pubsub_messages",
		"gcp_firestore_documents",
	} {
		var count int
		if err := testApp.app.Store().DB().QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Fatalf("%s has %d rows after admin bulk delete", table, count)
		}
	}
	resources, err := testApp.app.Store().ListResources("", "")
	if err != nil {
		t.Fatalf("list resources after table-backed deletion: %v", err)
	}
	if len(resources) != 0 {
		t.Fatalf("registry rows remain after table-backed deletion: %+v", resources)
	}
}

func TestAdminDeletionCleansPersistentProviderState(t *testing.T) {
	testApp := bootDeletionTestApp(t, true)
	ids := createDeletionClusters(t, testApp, "simulated")
	deleteClustersThroughAdmin(t, testApp, ids)
	assertDeletionStateCleared(t, testApp)
}

func TestAdminDeletionRemovesPersistentDockerContainers(t *testing.T) {
	if os.Getenv("NIMBUS_DOCKER_INTEGRATION") != "1" {
		t.Skip("set NIMBUS_DOCKER_INTEGRATION=1 with a Docker socket to run live K3s deletion")
	}
	docker := dockerx.Detect()
	if !docker.Available() {
		t.Skip("Docker daemon is unavailable")
	}
	testApp := bootDeletionTestApp(t, false)
	ids := createDeletionClusters(t, testApp, fmt.Sprintf("%x", time.Now().UnixNano()))

	containerIDs := make(map[string]string, 5)
	for _, provider := range []string{"eks", "rds", "aks", "gke", "sql"} {
		resourceID := ids[provider]
		resource, err := testApp.app.Store().GetResource(resourceID)
		if err != nil || resource == nil {
			t.Fatalf("load %s resource: resource=%v err=%v", provider, resource, err)
		}
		attrs := map[string]any{}
		if err := json.Unmarshal([]byte(resource.Attributes), &attrs); err != nil {
			t.Fatalf("decode %s attributes: %v", provider, err)
		}
		if provider == "aks" {
			attrs, _ = attrs["properties"].(map[string]any)
		}
		containerID, _ := attrs["containerId"].(string)
		if containerID == "" || attrs["simulated"] == true {
			t.Fatalf("%s did not create a real Docker child: %s", provider, resource.Attributes)
		}
		containerIDs[provider] = containerID
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, id := range containerIDs {
			_ = docker.StopRemove(ctx, id)
		}
	})

	deleteClustersThroughAdmin(t, testApp, ids)
	assertDeletionStateCleared(t, testApp)
	for provider, id := range containerIDs {
		_, err := docker.Raw().ContainerInspect(context.Background(), id, client.ContainerInspectOptions{})
		if !errdefs.IsNotFound(err) {
			t.Fatalf("%s container %s still exists after admin delete: %v", provider, id, err)
		}
	}
}
