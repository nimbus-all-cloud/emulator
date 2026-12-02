package gcp

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestGCSBucketObjectFlow covers create bucket → media upload → download →
// metadata get → list → delete object → delete bucket.
func TestGCSBucketObjectFlow(t *testing.T) {
	_, h := newTestEnv(t)

	// Create bucket.
	rec := doReq(t, h, "POST", "/gcp/storage/v1/b?project=nimbus-project",
		`{"name":"my-bucket","location":"us-east1"}`, map[string]string{"Content-Type": "application/json"})
	if rec.Code != 200 {
		t.Fatalf("create bucket: %d %s", rec.Code, rec.Body.String())
	}
	out := decodeJSON(t, rec)
	if out["name"] != "my-bucket" || out["kind"] != "storage#bucket" {
		t.Fatalf("unexpected bucket resource: %v", out)
	}

	// Duplicate create → 409 ALREADY_EXISTS.
	rec = doReq(t, h, "POST", "/gcp/storage/v1/b?project=nimbus-project",
		`{"name":"my-bucket"}`, nil)
	if rec.Code != 409 {
		t.Fatalf("duplicate bucket: want 409, got %d %s", rec.Code, rec.Body.String())
	}
	errOut := decodeJSON(t, rec)
	if e := errOut["error"].(map[string]any); e["status"] != "ALREADY_EXISTS" {
		t.Fatalf("error is not google.rpc.Status ALREADY_EXISTS: %v", errOut)
	}

	// Media upload.
	rec = doReq(t, h, "POST", "/gcp/upload/storage/v1/b/my-bucket/o?uploadType=media&name=hello.txt",
		"hello gcs", map[string]string{"Content-Type": "text/plain"})
	if rec.Code != 200 {
		t.Fatalf("media upload: %d %s", rec.Code, rec.Body.String())
	}
	out = decodeJSON(t, rec)
	if out["name"] != "hello.txt" || out["size"] != "9" {
		t.Fatalf("unexpected object resource: %v", out)
	}

	// Download via alt=media.
	rec = doReq(t, h, "GET", "/gcp/storage/v1/b/my-bucket/o/hello.txt?alt=media", "", nil)
	if rec.Code != 200 || rec.Body.String() != "hello gcs" {
		t.Fatalf("alt=media download: %d %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain" {
		t.Fatalf("content type: %q", ct)
	}

	// Signed-URL style access (X-Goog-* accepted, not validated).
	rec = doReq(t, h, "GET",
		"/gcp/my-bucket/hello.txt?X-Goog-Algorithm=GOOG4-RSA-SHA256&X-Goog-Signature=deadbeef", "", nil)
	if rec.Code != 200 || rec.Body.String() != "hello gcs" {
		t.Fatalf("signed-url get: %d %q", rec.Code, rec.Body.String())
	}

	// Multipart upload.
	boundary := "nimbus-boundary"
	var mp strings.Builder
	fmt.Fprintf(&mp, "--%s\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n", boundary)
	fmt.Fprintf(&mp, `{"name":"meta/obj.json","contentType":"application/json","metadata":{"k":"v"}}`+"\r\n")
	fmt.Fprintf(&mp, "--%s\r\nContent-Type: application/json\r\n\r\n", boundary)
	fmt.Fprintf(&mp, `{"a":1}`+"\r\n")
	fmt.Fprintf(&mp, "--%s--\r\n", boundary)
	rec = doReq(t, h, "POST", "/gcp/upload/storage/v1/b/my-bucket/o?uploadType=multipart",
		mp.String(), map[string]string{"Content-Type": "multipart/related; boundary=" + boundary})
	if rec.Code != 200 {
		t.Fatalf("multipart upload: %d %s", rec.Code, rec.Body.String())
	}
	out = decodeJSON(t, rec)
	if out["name"] != "meta/obj.json" || out["contentType"] != "application/json" {
		t.Fatalf("unexpected multipart object: %v", out)
	}

	// List objects with prefix.
	rec = doReq(t, h, "GET", "/gcp/storage/v1/b/my-bucket/o?prefix=meta/", "", nil)
	out = decodeJSON(t, rec)
	items, _ := out["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("prefix list: want 1 item, got %s", rec.Body.String())
	}

	// ACL patch (recorded).
	rec = doReq(t, h, "PATCH", "/gcp/storage/v1/b/my-bucket/acl/allUsers",
		`{"role":"READER"}`, nil)
	if rec.Code != 200 {
		t.Fatalf("acl patch: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, "GET", "/gcp/storage/v1/b/my-bucket", "", nil)
	out = decodeJSON(t, rec)
	acl, _ := out["acl"].([]any)
	if len(acl) != 1 {
		t.Fatalf("acl not recorded: %v", out["acl"])
	}

	// Non-empty bucket delete → conflict; delete objects then bucket.
	rec = doReq(t, h, "DELETE", "/gcp/storage/v1/b/my-bucket", "", nil)
	if rec.Code != 409 {
		t.Fatalf("non-empty delete: want 409, got %d", rec.Code)
	}
	for _, obj := range []string{"hello.txt", "meta/obj.json"} {
		rec = doReq(t, h, "DELETE", "/gcp/storage/v1/b/my-bucket/o/"+obj, "", nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("delete object %s: %d", obj, rec.Code)
		}
	}
	rec = doReq(t, h, "DELETE", "/gcp/storage/v1/b/my-bucket", "", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete bucket: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, "GET", "/gcp/storage/v1/b/my-bucket", "", nil)
	if rec.Code != 404 {
		t.Fatalf("get deleted bucket: want 404, got %d", rec.Code)
	}
}

// TestGCSRegistry verifies RegisterResource/DeregisterResource wiring.
func TestGCSRegistry(t *testing.T) {
	store, h := newTestEnv(t)
	doReq(t, h, "POST", "/gcp/storage/v1/b?project=nimbus-project", `{"name":"reg-bucket"}`, nil)
	res, err := store.ListResources("gcp", "storage")
	if err != nil || len(res) != 1 {
		t.Fatalf("registry: %v %v", res, err)
	}
	if res[0].Type != "bucket" || res[0].Name != "reg-bucket" {
		t.Fatalf("registry row: %+v", res[0])
	}
	doReq(t, h, "DELETE", "/gcp/storage/v1/b/reg-bucket", "", nil)
	res, _ = store.ListResources("gcp", "storage")
	if len(res) != 0 {
		t.Fatalf("registry not deregistered: %+v", res)
	}
}
