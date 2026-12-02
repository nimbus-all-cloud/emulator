package aws

// S3 emulation: REST-XML, path-style + virtual-host-style addressing,
// multipart uploads, versioning and canned ACLs per SPEC §5.

import (
	"context"
	"crypto/md5"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type s3Service struct{ svc }

func newS3(d gateway.Deps) gateway.Service { return &s3Service{svc{deps: d}} }

func (s *s3Service) Provider() string { return "aws" }
func (s *s3Service) Name() string     { return "s3" }

func (s *s3Service) Migrations() []db.Migration {
	blob := blobType(s.store())
	return []db.Migration{{
		Name: "aws/s3/001_init",
		SQL: `
CREATE TABLE IF NOT EXISTS aws_s3_buckets (
	workspace TEXT NOT NULL DEFAULT 'default',
	name TEXT NOT NULL,
	region TEXT NOT NULL DEFAULT '',
	attributes TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, name)
);
CREATE TABLE IF NOT EXISTS aws_s3_objects (
	workspace TEXT NOT NULL DEFAULT 'default',
	bucket TEXT NOT NULL,
	key TEXT NOT NULL,
	version_id TEXT NOT NULL DEFAULT '',
	data ` + blob + ` NOT NULL,
	size INTEGER NOT NULL DEFAULT 0,
	etag TEXT NOT NULL DEFAULT '',
	content_type TEXT NOT NULL DEFAULT '',
	metadata TEXT NOT NULL DEFAULT '{}',
	is_delete_marker INTEGER NOT NULL DEFAULT 0,
	created_at TEXT,
	updated_at TEXT,
	PRIMARY KEY (workspace, bucket, key, version_id)
);
CREATE TABLE IF NOT EXISTS aws_s3_uploads (
	workspace TEXT NOT NULL DEFAULT 'default',
	upload_id TEXT NOT NULL,
	bucket TEXT NOT NULL,
	key TEXT NOT NULL,
	content_type TEXT NOT NULL DEFAULT '',
	metadata TEXT NOT NULL DEFAULT '{}',
	created_at TEXT,
	PRIMARY KEY (workspace, upload_id)
);
CREATE TABLE IF NOT EXISTS aws_s3_parts (
	workspace TEXT NOT NULL DEFAULT 'default',
	upload_id TEXT NOT NULL,
	part_number INTEGER NOT NULL,
	data ` + blob + ` NOT NULL,
	etag TEXT NOT NULL DEFAULT '',
	size INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (workspace, upload_id, part_number)
);`}}
}

func (s *s3Service) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("/", s.serve)
}

// bucketAttrs is the canonical bucket state in aws_s3_buckets.attributes.
type bucketAttrs struct {
	Versioning string `json:"versioning,omitempty"` // "" | "Enabled" | "Suspended"
	ACL        string `json:"acl,omitempty"`        // canned ACL, default "private"
	Website    bool   `json:"website,omitempty"`
}

func (s *s3Service) serve(w http.ResponseWriter, r *http.Request) {
	bucket, key := splitS3Path(r)
	q := r.URL.Query()

	if bucket == "" {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			s.listBuckets(w, r)
			return
		}
		s3Error(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "method not supported", r.URL.Path)
		return
	}

	if key == "" {
		s.serveBucket(w, r, bucket, q)
		return
	}
	s.serveObject(w, r, bucket, key, q)
}

// splitS3Path extracts bucket/key, honoring virtual-host style
// (bucket.host) by consulting the x-amz-bucket hint set by Host parsing.
func splitS3Path(r *http.Request) (bucket, key string) {
	p := strings.TrimPrefix(r.URL.Path, "/")
	if i := strings.IndexByte(p, '/'); i >= 0 {
		bucket, key = p[:i], p[i+1:]
	} else {
		bucket = p
	}
	// Virtual-host style: <bucket>.s3.<host> — the router strips nothing, so
	// detect a bucket prefix on the Host header when the first path segment
	// looks like a service name.
	host := r.Host
	if i := strings.IndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	parts := strings.Split(host, ".")
	if len(parts) >= 3 && (parts[1] == "s3" || (parts[1] != "aws" && bucket != "" && parts[1] != "localhost" && host != "localhost")) {
		if parts[1] == "s3" {
			vh := parts[0]
			if bucket != "" {
				key = bucket + "/" + key
				if strings.HasSuffix(key, "/") {
					key = strings.TrimSuffix(key, "/")
				}
			}
			bucket = vh
		}
	}
	return bucket, key
}

func (s *s3Service) bucketExists(ctx context.Context, name string) bool {
	row, _ := s.getPrimary(ctx, "aws_s3_buckets", name)
	return row != nil
}

func (s *s3Service) bucketAttrs(ctx context.Context, name string) bucketAttrs {
	row, _ := s.getPrimary(ctx, "aws_s3_buckets", name)
	var a bucketAttrs
	if row != nil {
		a.ACL = "private"
		unmarshalJSON(row.Attributes, &a)
	}
	return a
}

// --- bucket-level operations ---

func (s *s3Service) serveBucket(w http.ResponseWriter, r *http.Request, bucket string, q url.Values) {
	has := func(k string) bool { _, ok := q[k]; return ok }
	switch r.Method {
	case http.MethodPut:
		switch {
		case has("acl"):
			s.putBucketACL(w, r, bucket)
		case has("versioning"):
			s.putBucketVersioning(w, r, bucket)
		case has("website"), has("tagging"), has("cors"), has("lifecycle"), has("lifecycle2"),
			has("policy"), has("encryption"), has("object-lock"), has("replication"),
			has("ownershipControls"), has("publicAccessBlock"), has("accelerate"),
			has("requestPayment"), has("logging"), has("notification"), has("analytics"),
			has("metrics"), has("inventory"), has("intelligent-tiering"):
			s.putBucketSubresource(w, r, bucket)
		default:
			s.createBucket(w, r, bucket)
		}
	case http.MethodGet, http.MethodHead:
		if !s.bucketExists(r.Context(), bucket) {
			s3Error(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist", "/"+bucket)
			return
		}
		w.Header().Set("X-Amz-Bucket-Region", s.region())
		switch {
		case has("acl"):
			s.getBucketACL(r.Context(), w, bucket)
		case has("versioning"):
			s.getBucketVersioning(r.Context(), w, bucket)
		case has("location"):
			fmt.Fprintf(w, "%s<LocationConstraint xmlns=\"http://s3.amazonaws.com/doc/2006-03-01/\">%s</LocationConstraint>", xmlDecl, xmlEsc(s.region()))
		case has("uploads"):
			s.listMultipartUploads(r.Context(), w, bucket)
		case has("versions"):
			s.listObjectVersions(r.Context(), w, bucket, q)
		case has("tagging"):
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprintf(w, "%s<Tagging xmlns=\"http://s3.amazonaws.com/doc/2006-03-01/\"><TagSet/></Tagging>", xmlDecl)
		case has("policy"), has("cors"), has("website"), has("lifecycle"), has("lifecycle2"),
			has("encryption"), has("object-lock"), has("replication"), has("ownershipControls"),
			has("publicAccessBlock"), has("accelerate"), has("requestPayment"), has("logging"),
			has("notification"), has("analytics"), has("metrics"), has("inventory"),
			has("intelligent-tiering"):
			s.getBucketSubresource(w, r, bucket, q)
		default:
			s.listObjects(r.Context(), w, bucket, q)
		}
	case http.MethodDelete:
		switch {
		case has("website"), has("tagging"), has("cors"), has("lifecycle"), has("lifecycle2"),
			has("policy"), has("encryption"), has("object-lock"), has("replication"),
			has("ownershipControls"), has("publicAccessBlock"), has("accelerate"),
			has("requestPayment"), has("logging"), has("notification"), has("analytics"),
			has("metrics"), has("inventory"), has("intelligent-tiering"):
			w.WriteHeader(http.StatusNoContent)
		default:
			s.deleteBucket(r.Context(), w, bucket)
		}
	case http.MethodPost:
		if has("delete") {
			s.deleteObjects(w, r, bucket)
			return
		}
		s3Error(w, http.StatusNotImplemented, "NotImplemented", "bucket operation not implemented", "/"+bucket)
	default:
		s3Error(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "method not supported", "/"+bucket)
	}
}

// getBucketSubresource returns the empty/default responses expected during a
// Terraform AWS provider refresh. Missing optional configurations are 404
// service errors, not a successful ListObjects document: the latter makes the
// provider parse XML as a policy JSON string and abort an otherwise valid
// bucket apply.
func (s *s3Service) getBucketSubresource(w http.ResponseWriter, r *http.Request, bucket string, q url.Values) {
	has := func(k string) bool { _, ok := q[k]; return ok }
	resource := "/" + bucket
	switch {
	case has("policy"):
		s3Error(w, http.StatusNotFound, "NoSuchBucketPolicy", "The bucket policy does not exist", resource)
	case has("cors"):
		s3Error(w, http.StatusNotFound, "NoSuchCORSConfiguration", "The CORS configuration does not exist", resource)
	case has("website"):
		s3Error(w, http.StatusNotFound, "NoSuchWebsiteConfiguration", "The website configuration does not exist", resource)
	case has("lifecycle"), has("lifecycle2"):
		s3Error(w, http.StatusNotFound, "NoSuchLifecycleConfiguration", "The lifecycle configuration does not exist", resource)
	case has("encryption"):
		s3Error(w, http.StatusNotFound, "ServerSideEncryptionConfigurationNotFoundError", "The server-side encryption configuration was not found", resource)
	case has("object-lock"):
		s3Error(w, http.StatusNotFound, "ObjectLockConfigurationNotFoundError", "The object lock configuration was not found", resource)
	case has("replication"):
		s3Error(w, http.StatusNotFound, "ReplicationConfigurationNotFoundError", "The replication configuration was not found", resource)
	case has("ownershipControls"):
		s3Error(w, http.StatusNotFound, "OwnershipControlsNotFoundError", "The ownership controls were not found", resource)
	case has("publicAccessBlock"):
		s3Error(w, http.StatusNotFound, "NoSuchPublicAccessBlockConfiguration", "The public access block configuration was not found", resource)
	case has("accelerate"):
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprintf(w, "%s<AccelerateConfiguration xmlns=\"http://s3.amazonaws.com/doc/2006-03-01/\"/>", xmlDecl)
	case has("requestPayment"):
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprintf(w, "%s<RequestPaymentConfiguration xmlns=\"http://s3.amazonaws.com/doc/2006-03-01/\"><Payer>BucketOwner</Payer></RequestPaymentConfiguration>", xmlDecl)
	case has("logging"):
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprintf(w, "%s<BucketLoggingStatus xmlns=\"http://s3.amazonaws.com/doc/2006-03-01/\"/>", xmlDecl)
	case has("notification"):
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprintf(w, "%s<NotificationConfiguration xmlns=\"http://s3.amazonaws.com/doc/2006-03-01/\"/>", xmlDecl)
	case has("analytics"):
		s3Error(w, http.StatusNotFound, "NoSuchAnalyticsConfiguration", "The analytics configuration does not exist", resource)
	case has("metrics"):
		s3Error(w, http.StatusNotFound, "NoSuchMetricsConfiguration", "The metrics configuration does not exist", resource)
	case has("inventory"):
		s3Error(w, http.StatusNotFound, "NoSuchInventoryConfiguration", "The inventory configuration does not exist", resource)
	case has("intelligent-tiering"):
		s3Error(w, http.StatusNotFound, "NoSuchIntelligentTieringConfiguration", "The intelligent tiering configuration does not exist", resource)
	}
}

func (s *s3Service) createBucket(w http.ResponseWriter, r *http.Request, bucket string) {
	if s.bucketExists(r.Context(), bucket) {
		w.Header().Set("Location", "/"+bucket)
		return // idempotent (emulator leniency)
	}
	acl := r.Header.Get("X-Amz-Acl")
	if acl == "" {
		acl = "private"
	}
	attrs, _ := marshalJSON(bucketAttrs{ACL: acl})
	if err := s.putPrimary(r.Context(), "aws_s3_buckets", bucket, s.region(), attrs, nil, nil); err != nil {
		s3Error(w, http.StatusInternalServerError, "InternalError", err.Error(), "/"+bucket)
		return
	}
	s.register(r.Context(), "s3", "bucket", bucket, s.region(), bucketAttrs{ACL: acl})
	w.Header().Set("Location", "/"+bucket)
}

func (s *s3Service) deleteBucket(ctx context.Context, w http.ResponseWriter, bucket string) {
	if !s.bucketExists(ctx, bucket) {
		s3Error(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist", "/"+bucket)
		return
	}
	var n int
	s.store().DB().QueryRow(s.store().Rebind(
		`SELECT COUNT(*) FROM aws_s3_objects WHERE workspace = ? AND bucket = ?`), workspacectx.From(ctx), bucket).Scan(&n)
	if n > 0 {
		s3Error(w, http.StatusConflict, "BucketNotEmpty", "The bucket you tried to delete is not empty", "/"+bucket)
		return
	}
	s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_s3_uploads WHERE workspace = ? AND bucket = ?`), workspacectx.From(ctx), bucket)
	s.deletePrimary(ctx, "aws_s3_buckets", bucket)
	s.deregister(ctx, "s3", "bucket", bucket)
	w.WriteHeader(http.StatusNoContent)
}

func (s *s3Service) listBuckets(w http.ResponseWriter, r *http.Request) {
	rows, err := s.listPrimary(r.Context(), "aws_s3_buckets")
	if err != nil {
		s3Error(w, http.StatusInternalServerError, "InternalError", err.Error(), "/")
		return
	}
	var b strings.Builder
	b.WriteString(xmlDecl)
	b.WriteString(`<ListAllMyBucketsResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
	fmt.Fprintf(&b, `<Owner><ID>%x</ID><DisplayName>nimbus</DisplayName></Owner><Buckets>`, md5.Sum([]byte(accountID)))
	for _, row := range rows {
		created := row.CreatedAt
		if created == "" {
			created = s.nowTS(r.Context())
		}
		fmt.Fprintf(&b, `<Bucket><Name>%s</Name><CreationDate>%s</CreationDate></Bucket>`, xmlEsc(row.Name), xmlEsc(created))
	}
	b.WriteString(`</Buckets></ListAllMyBucketsResult>`)
	w.Header().Set("Content-Type", "application/xml")
	io.WriteString(w, b.String())
}

func (s *s3Service) putBucketACL(w http.ResponseWriter, r *http.Request, bucket string) {
	if !s.bucketExists(r.Context(), bucket) {
		s3Error(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist", "/"+bucket)
		return
	}
	acl := r.Header.Get("X-Amz-Acl")
	if acl == "" {
		acl = "private"
	}
	s.updateAttrs(r.Context(), "aws_s3_buckets", bucket, func(a map[string]any) { a["acl"] = acl })
	w.WriteHeader(http.StatusOK)
}

func (s *s3Service) getBucketACL(ctx context.Context, w http.ResponseWriter, bucket string) {
	a := s.bucketAttrs(ctx, bucket)
	if a.ACL == "" {
		a.ACL = "private"
	}
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprintf(w, "%s<AccessControlPolicy xmlns=\"http://s3.amazonaws.com/doc/2006-03-01/\">"+
		`<Owner><ID>%x</ID><DisplayName>nimbus</DisplayName></Owner>`+
		`<AccessControlList><Grant><Grantee xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="CanonicalUser">`+
		`<ID>%x</ID><DisplayName>nimbus</DisplayName></Grantee><Permission>FULL_CONTROL</Permission></Grant></AccessControlList>`+
		`</AccessControlPolicy><!-- canned-acl: %s -->`, xmlDecl, md5.Sum([]byte(accountID)), md5.Sum([]byte(accountID)), xmlEsc(a.ACL))
}

func (s *s3Service) putBucketVersioning(w http.ResponseWriter, r *http.Request, bucket string) {
	if !s.bucketExists(r.Context(), bucket) {
		s3Error(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist", "/"+bucket)
		return
	}
	body, _ := io.ReadAll(r.Body)
	status := ""
	if i := strings.Index(string(body), "<Status>"); i >= 0 {
		rest := string(body)[i+len("<Status>"):]
		if j := strings.Index(rest, "</Status>"); j >= 0 {
			status = rest[:j]
		}
	}
	s.updateAttrs(r.Context(), "aws_s3_buckets", bucket, func(a map[string]any) {
		if status == "" {
			delete(a, "versioning")
		} else {
			a["versioning"] = status
		}
	})
	w.WriteHeader(http.StatusOK)
}

func (s *s3Service) getBucketVersioning(ctx context.Context, w http.ResponseWriter, bucket string) {
	a := s.bucketAttrs(ctx, bucket)
	w.Header().Set("Content-Type", "application/xml")
	if a.Versioning == "" {
		fmt.Fprintf(w, "%s<VersioningConfiguration xmlns=\"http://s3.amazonaws.com/doc/2006-03-01/\"/>", xmlDecl)
		return
	}
	fmt.Fprintf(w, "%s<VersioningConfiguration xmlns=\"http://s3.amazonaws.com/doc/2006-03-01/\"><Status>%s</Status></VersioningConfiguration>", xmlDecl, xmlEsc(a.Versioning))
}

func (s *s3Service) putBucketSubresource(w http.ResponseWriter, r *http.Request, bucket string) {
	if !s.bucketExists(r.Context(), bucket) {
		s3Error(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist", "/"+bucket)
		return
	}
	w.WriteHeader(http.StatusOK) // recorded/accepted, no-op semantics
}
