package aws

// S3 flow tests: bucket + object lifecycle, ListObjectsV2, versioning,
// multipart upload, canned ACLs, resource-registry write-through.

import (
	"net/http"
	"strings"
	"testing"
)

func TestS3BucketObjectFlow(t *testing.T) {
	srv, store := newAWSHarness(t)
	base := srv.URL + "/aws"

	// CreateBucket
	code, body := doReq(t, http.MethodPut, base+"/test-bucket", sigV4("s3"), nil)
	if code != http.StatusOK {
		t.Fatalf("CreateBucket: %d %s", code, body)
	}

	// ListBuckets
	code, body = doReq(t, http.MethodGet, base+"/", sigV4("s3"), nil)
	if code != http.StatusOK || !strings.Contains(string(body), "<Name>test-bucket</Name>") {
		t.Fatalf("ListBuckets: %d %s", code, body)
	}

	// Registry write-through.
	res, err := store.ListResources("aws", "s3")
	if err != nil || len(res) != 1 || res[0].Type != "bucket" || res[0].Name != "test-bucket" {
		t.Fatalf("registry: %v %+v", err, res)
	}

	// PutObject / GetObject / HeadObject
	code, body = doReq(t, http.MethodPut, base+"/test-bucket/hello.txt", sigV4("s3"), []byte("hello nimbus"))
	if code != http.StatusOK {
		t.Fatalf("PutObject: %d %s", code, body)
	}
	code, body = doReq(t, http.MethodGet, base+"/test-bucket/hello.txt", sigV4("s3"), nil)
	if code != http.StatusOK || string(body) != "hello nimbus" {
		t.Fatalf("GetObject: %d %q", code, body)
	}
	code, _ = doReq(t, http.MethodHead, base+"/test-bucket/hello.txt", sigV4("s3"), nil)
	if code != http.StatusOK {
		t.Fatalf("HeadObject: %d", code)
	}

	// ListObjectsV2 with prefix.
	code, body = doReq(t, http.MethodGet, base+"/test-bucket?list-type=2&prefix=hell", sigV4("s3"), nil)
	if code != http.StatusOK || !strings.Contains(string(body), "<Key>hello.txt</Key>") {
		t.Fatalf("ListObjectsV2: %d %s", code, body)
	}

	// Missing object → NoSuchKey 404 XML error.
	code, body = doReq(t, http.MethodGet, base+"/test-bucket/nope.txt", sigV4("s3"), nil)
	if code != http.StatusNotFound || !strings.Contains(string(body), "NoSuchKey") {
		t.Fatalf("GetObject missing: %d %s", code, body)
	}

	// DeleteObject + DeleteBucket.
	code, _ = doReq(t, http.MethodDelete, base+"/test-bucket/hello.txt", sigV4("s3"), nil)
	if code != http.StatusNoContent {
		t.Fatalf("DeleteObject: %d", code)
	}
	code, _ = doReq(t, http.MethodDelete, base+"/test-bucket", sigV4("s3"), nil)
	if code != http.StatusNoContent {
		t.Fatalf("DeleteBucket: %d", code)
	}
	res, _ = store.ListResources("aws", "s3")
	if len(res) != 0 {
		t.Fatalf("registry after delete: %+v", res)
	}
}

func TestS3Versioning(t *testing.T) {
	srv, _ := newAWSHarness(t)
	base := srv.URL + "/aws"

	doReq(t, http.MethodPut, base+"/vb", sigV4("s3"), nil)
	code, body := doReq(t, http.MethodPut, base+"/vb?versioning", sigV4("s3"),
		[]byte(`<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>`))
	if code != http.StatusOK {
		t.Fatalf("PutBucketVersioning: %d %s", code, body)
	}
	doReq(t, http.MethodPut, base+"/vb/k.txt", sigV4("s3"), []byte("v1"))
	doReq(t, http.MethodPut, base+"/vb/k.txt", sigV4("s3"), []byte("v2"))

	code, body = doReq(t, http.MethodGet, base+"/vb/k.txt", sigV4("s3"), nil)
	if string(body) != "v2" {
		t.Fatalf("latest version: %d %q", code, body)
	}
	code, body = doReq(t, http.MethodGet, base+"/vb?versions", sigV4("s3"), nil)
	if !strings.Contains(string(body), "<Version>") {
		t.Fatalf("ListObjectVersions: %d %s", code, body)
	}
	// Delete creates a delete marker; subsequent GET 404s.
	doReq(t, http.MethodDelete, base+"/vb/k.txt", sigV4("s3"), nil)
	code, _ = doReq(t, http.MethodGet, base+"/vb/k.txt", sigV4("s3"), nil)
	if code != http.StatusNotFound {
		t.Fatalf("after delete marker: %d", code)
	}
}

func TestS3Multipart(t *testing.T) {
	srv, _ := newAWSHarness(t)
	base := srv.URL + "/aws"

	doReq(t, http.MethodPut, base+"/mb", sigV4("s3"), nil)
	code, body := doReq(t, http.MethodPost, base+"/mb/big.bin?uploads", sigV4("s3"), nil)
	if code != http.StatusOK || !strings.Contains(string(body), "<UploadId>") {
		t.Fatalf("CreateMultipartUpload: %d %s", code, body)
	}
	uploadID := between(string(body), "<UploadId>", "</UploadId>")

	part1 := strings.Repeat("a", 10)
	part2 := strings.Repeat("b", 10)
	code, _ = doReq(t, http.MethodPut, base+"/mb/big.bin?uploadId="+uploadID+"&partNumber=1", sigV4("s3"), []byte(part1))
	if code != http.StatusOK {
		t.Fatalf("UploadPart 1: %d", code)
	}
	code, _ = doReq(t, http.MethodPut, base+"/mb/big.bin?uploadId="+uploadID+"&partNumber=2", sigV4("s3"), []byte(part2))
	if code != http.StatusOK {
		t.Fatalf("UploadPart 2: %d", code)
	}

	complete := `<CompleteMultipartUpload><Part><PartNumber>1</PartNumber><ETag>"x"</ETag></Part><Part><PartNumber>2</PartNumber><ETag>"y"</ETag></Part></CompleteMultipartUpload>`
	code, body = doReq(t, http.MethodPost, base+"/mb/big.bin?uploadId="+uploadID, sigV4("s3"), []byte(complete))
	if code != http.StatusOK || !strings.Contains(string(body), "CompleteMultipartUploadResult") {
		t.Fatalf("CompleteMultipartUpload: %d %s", code, body)
	}
	code, body = doReq(t, http.MethodGet, base+"/mb/big.bin", sigV4("s3"), nil)
	if string(body) != part1+part2 {
		t.Fatalf("multipart content: %d %q", code, body)
	}
	// ETag carries the multipart suffix "-2".
	code, body = doReq(t, http.MethodGet, base+"/mb?list-type=2", sigV4("s3"), nil)
	if !strings.Contains(string(body), "-2") {
		t.Fatalf("multipart etag: %s", body)
	}
}

func TestS3CannedACL(t *testing.T) {
	srv, _ := newAWSHarness(t)
	base := srv.URL + "/aws"

	hdr := sigV4("s3")
	hdr["X-Amz-Acl"] = "public-read"
	code, _ := doReq(t, http.MethodPut, base+"/acl-bucket", hdr, nil)
	if code != http.StatusOK {
		t.Fatalf("CreateBucket with ACL: %d", code)
	}
	code, body := doReq(t, http.MethodGet, base+"/acl-bucket?acl", sigV4("s3"), nil)
	if code != http.StatusOK || !strings.Contains(string(body), "AccessControlPolicy") {
		t.Fatalf("GetBucketAcl: %d %s", code, body)
	}
}

func TestS3TerraformRefreshSubresources(t *testing.T) {
	srv, _ := newAWSHarness(t)
	base := srv.URL + "/aws"
	doReq(t, http.MethodPut, base+"/tf-bucket", sigV4("s3"), nil)

	missing := map[string]string{
		"policy":              "NoSuchBucketPolicy",
		"cors":                "NoSuchCORSConfiguration",
		"website":             "NoSuchWebsiteConfiguration",
		"lifecycle":           "NoSuchLifecycleConfiguration",
		"encryption":          "ServerSideEncryptionConfigurationNotFoundError",
		"object-lock":         "ObjectLockConfigurationNotFoundError",
		"replication":         "ReplicationConfigurationNotFoundError",
		"ownershipControls":   "OwnershipControlsNotFoundError",
		"publicAccessBlock":   "NoSuchPublicAccessBlockConfiguration",
		"analytics":           "NoSuchAnalyticsConfiguration",
		"metrics":             "NoSuchMetricsConfiguration",
		"inventory":           "NoSuchInventoryConfiguration",
		"intelligent-tiering": "NoSuchIntelligentTieringConfiguration",
	}
	for query, errorCode := range missing {
		code, body := doReq(t, http.MethodGet, base+"/tf-bucket?"+query, sigV4("s3"), nil)
		if code != http.StatusNotFound || !strings.Contains(string(body), "<Code>"+errorCode+"</Code>") {
			t.Errorf("GET ?%s: %d %s", query, code, body)
		}
	}

	defaults := map[string]string{
		"accelerate":     "AccelerateConfiguration",
		"requestPayment": "RequestPaymentConfiguration",
		"logging":        "BucketLoggingStatus",
		"notification":   "NotificationConfiguration",
	}
	for query, root := range defaults {
		code, body := doReq(t, http.MethodGet, base+"/tf-bucket?"+query, sigV4("s3"), nil)
		if code != http.StatusOK || !strings.Contains(string(body), "<"+root) {
			t.Errorf("GET ?%s: %d %s", query, code, body)
		}
	}
}

func TestS3VirtualHostStyle(t *testing.T) {
	srv, _ := newAWSHarness(t)
	base := srv.URL + "/aws"

	doReq(t, http.MethodPut, base+"/vhb", sigV4("s3"), nil)
	doReq(t, http.MethodPut, base+"/vhb/obj.txt", sigV4("s3"), []byte("vh"))
	// Virtual-host style: bucket moves into the Host header.
	req, _ := http.NewRequest(http.MethodGet, base+"/obj.txt", nil)
	req.Host = "vhb.s3.localhost"
	req.Header.Set("Authorization", sigV4("s3")["Authorization"])
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("vh get: %v", err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 64)
	n, _ := resp.Body.Read(buf)
	if resp.StatusCode != http.StatusOK || string(buf[:n]) != "vh" {
		t.Fatalf("virtual-host get: %d %q", resp.StatusCode, buf[:n])
	}
}

func TestTerraformStyleImportRowVisible(t *testing.T) {
	srv, store := newAWSHarness(t)
	// Simulate a terraform-imported minimal row (contract addendum A).
	_, err := store.DB().Exec(`INSERT INTO aws_s3_buckets (name, region, attributes, created_at, updated_at)
		VALUES ('imported-bucket', 'us-east-1', '{"acl":"private"}', '2024-01-01T00:00:00Z', '2024-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatalf("insert import row: %v", err)
	}
	code, body := doReq(t, http.MethodGet, srv.URL+"/aws/", sigV4("s3"), nil)
	if code != http.StatusOK || !strings.Contains(string(body), "<Name>imported-bucket</Name>") {
		t.Fatalf("imported bucket not listed: %d %s", code, body)
	}
}

func between(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	s = s[i+len(start):]
	if j := strings.Index(s, end); j >= 0 {
		return s[:j]
	}
	return ""
}
