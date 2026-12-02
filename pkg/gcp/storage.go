package gcp

import (
	"context"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// storageService implements SPEC §7 Cloud Storage: the JSON API
// (/storage/v1/b buckets + /storage/v1/b/{b}/o objects), object upload via
// /upload/storage/v1/b/{b}/o (media + multipart), ACL patch (recorded) and
// signed-URL / path-style access (/{bucket}/{object}?X-Goog-... accepted,
// signature never validated).
type storageService struct {
	base
}

func newStorageService(b base) *storageService { return &storageService{base: b} }

func (s *storageService) Name() string { return "storage" }
func (s *storageService) Migrations() []db.Migration {
	return storageMigrations(s.store())
}

const gcsXMLNS = "http://storage.googleapis.com"

func (s *storageService) RegisterHTTP(mux *http.ServeMux) {
	// Buckets.
	mux.HandleFunc("POST /storage/v1/b", s.insertBucket)
	mux.HandleFunc("GET /storage/v1/b", s.listBuckets)
	mux.HandleFunc("GET /storage/v1/b/{bucket}", s.getBucket)
	mux.HandleFunc("DELETE /storage/v1/b/{bucket}", s.deleteBucket)
	mux.HandleFunc("PATCH /storage/v1/b/{bucket}", s.patchBucket)
	mux.HandleFunc("PATCH /storage/v1/b/{bucket}/acl/{entity...}", s.patchBucketACL)
	// Objects (metadata API).
	mux.HandleFunc("GET /storage/v1/b/{bucket}/o", s.listObjects)
	mux.HandleFunc("GET /storage/v1/b/{bucket}/o/{object...}", s.getObject)
	mux.HandleFunc("DELETE /storage/v1/b/{bucket}/o/{object...}", s.deleteObject)
	// Uploads (media + multipart).
	mux.HandleFunc("POST /upload/storage/v1/b/{bucket}/o", s.uploadObject)
	// Signed-URL / path-style access (X-Goog-* params accepted, unvalidated).
	mux.HandleFunc("GET /{bucket}/{object...}", s.signedGet)
	mux.HandleFunc("PUT /{bucket}/{object...}", s.signedPut)
	mux.HandleFunc("DELETE /{bucket}/{object...}", s.deleteObjectSigned)
}

// bucketJSON renders the canonical storage#bucket resource for a row,
// overlaying row columns onto stored attributes so minimal externally
// inserted rows (terraform import) still serialize correctly (addendum A).
func bucketJSON(row *primaryRow) map[string]any {
	attrs := decodeAttrs(row.Attributes)
	out := map[string]any{}
	for k, v := range attrs {
		out[k] = v
	}
	if _, ok := out["kind"]; !ok {
		out["kind"] = "storage#bucket"
	}
	out["name"] = row.Name
	if _, ok := out["id"]; !ok {
		out["id"] = row.Name
	}
	if _, ok := out["selfLink"]; !ok {
		out["selfLink"] = "/storage/v1/b/" + row.Name
	}
	if _, ok := out["location"]; !ok || out["location"] == "" {
		if row.Region != "" {
			out["location"] = strings.ToUpper(row.Region)
		} else {
			out["location"] = "US"
		}
	}
	if _, ok := out["storageClass"]; !ok {
		out["storageClass"] = "STANDARD"
	}
	if _, ok := out["timeCreated"]; !ok {
		out["timeCreated"] = row.CreatedAt
	}
	if _, ok := out["updated"]; !ok {
		out["updated"] = row.UpdatedAt
	}
	if _, ok := out["acl"]; !ok {
		out["acl"] = []any{}
	}
	if _, ok := out["metageneration"]; !ok {
		out["metageneration"] = "1"
	}
	return out
}

func (s *storageService) insertBucket(w http.ResponseWriter, r *http.Request) {
	body, err := readJSONBody(r)
	if err != nil {
		badRequest(w, "invalid JSON body: "+err.Error())
		return
	}
	name := str(body, "name")
	if name == "" {
		badRequest(w, "bucket name is required")
		return
	}
	project := normalizeProject(r.URL.Query().Get("project"))
	if existing, _ := s.getPrimary(r.Context(), "gcp_gcs_buckets", name); existing != nil {
		alreadyExists(w, fmt.Sprintf("bucket %s already exists", name))
		return
	}
	region := strings.ToLower(strOr(body, "location", "us"))
	attrs := map[string]any{}
	for k, v := range body {
		attrs[k] = v
	}
	attrs["name"] = name
	attrs["id"] = name
	attrs["kind"] = "storage#bucket"
	attrs["selfLink"] = "/storage/v1/b/" + name
	attrs["project"] = project
	attrs["location"] = strings.ToUpper(region)
	if _, ok := attrs["storageClass"]; !ok {
		attrs["storageClass"] = "STANDARD"
	}
	if _, ok := attrs["acl"]; !ok {
		attrs["acl"] = []any{}
	}
	now := s.now(r.Context())
	attrs["timeCreated"] = now
	attrs["updated"] = now
	attrs["metageneration"] = "1"
	if err := s.putPrimary(r.Context(), "gcp_gcs_buckets", name, region, mustJSON(attrs), nil, nil); err != nil {
		internalErr(w, "insert bucket: "+err.Error())
		return
	}
	s.register(r.Context(), "storage", "bucket", name, region, attrs)
	row, _ := s.getPrimary(r.Context(), "gcp_gcs_buckets", name)
	writeJSON(w, http.StatusOK, bucketJSON(row))
}

func (s *storageService) listBuckets(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.URL.Query().Get("project"))
	rows, err := s.listPrimary(r.Context(), "gcp_gcs_buckets", "")
	if err != nil {
		internalErr(w, "list buckets: "+err.Error())
		return
	}
	items := []any{}
	for i := range rows {
		attrs := decodeAttrs(rows[i].Attributes)
		// Buckets carry their project in attributes; externally imported
		// minimal rows without a project are always listed.
		if p := str(attrs, "project"); p != "" && p != project {
			continue
		}
		items = append(items, bucketJSON(&rows[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"kind": "storage#buckets", "items": items})
}

func (s *storageService) getBucket(w http.ResponseWriter, r *http.Request) {
	row, err := s.getPrimary(r.Context(), "gcp_gcs_buckets", r.PathValue("bucket"))
	if err != nil {
		internalErr(w, "get bucket: "+err.Error())
		return
	}
	if row == nil {
		notFound(w, fmt.Sprintf("bucket %s not found", r.PathValue("bucket")))
		return
	}
	writeJSON(w, http.StatusOK, bucketJSON(row))
}

func (s *storageService) deleteBucket(w http.ResponseWriter, r *http.Request) {
	bucket := r.PathValue("bucket")
	row, err := s.getPrimary(r.Context(), "gcp_gcs_buckets", bucket)
	if err != nil {
		internalErr(w, "delete bucket: "+err.Error())
		return
	}
	if row == nil {
		notFound(w, fmt.Sprintf("bucket %s not found", bucket))
		return
	}
	var n int
	if err := s.store().DB().QueryRow(s.store().Rebind(
		`SELECT COUNT(1) FROM gcp_gcs_objects WHERE workspace = ? AND bucket = ?`), workspacectx.From(r.Context()), bucket).Scan(&n); err == nil && n > 0 {
		statusError(w, 409, "CONFLICT", fmt.Sprintf("bucket %s is not empty", bucket))
		return
	}
	_, _ = s.store().DB().Exec(s.store().Rebind(`DELETE FROM gcp_gcs_objects WHERE workspace = ? AND bucket = ?`), workspacectx.From(r.Context()), bucket)
	if err := s.deletePrimary(r.Context(), "gcp_gcs_buckets", bucket); err != nil {
		internalErr(w, "delete bucket: "+err.Error())
		return
	}
	s.deregister(r.Context(), "storage", "bucket", bucket)
	w.WriteHeader(http.StatusNoContent)
}

// patchBucket merges the PATCH body into the stored bucket attributes; the
// acl key is recorded verbatim (SPEC §7: "ACL patch (record)").
func (s *storageService) patchBucket(w http.ResponseWriter, r *http.Request) {
	bucket := r.PathValue("bucket")
	row, err := s.getPrimary(r.Context(), "gcp_gcs_buckets", bucket)
	if err != nil {
		internalErr(w, "patch bucket: "+err.Error())
		return
	}
	if row == nil {
		notFound(w, fmt.Sprintf("bucket %s not found", bucket))
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		badRequest(w, "invalid JSON body: "+err.Error())
		return
	}
	attrs := decodeAttrs(row.Attributes)
	for k, v := range body {
		attrs[k] = v
	}
	attrs["updated"] = s.now(r.Context())
	if err := s.putPrimary(r.Context(), "gcp_gcs_buckets", bucket, row.Region, mustJSON(attrs), nil, nil); err != nil {
		internalErr(w, "patch bucket: "+err.Error())
		return
	}
	s.register(r.Context(), "storage", "bucket", bucket, row.Region, attrs)
	row, _ = s.getPrimary(r.Context(), "gcp_gcs_buckets", bucket)
	writeJSON(w, http.StatusOK, bucketJSON(row))
}

// patchBucketACL records a single ACL entry (PATCH .../acl/{entity}).
func (s *storageService) patchBucketACL(w http.ResponseWriter, r *http.Request) {
	bucket := r.PathValue("bucket")
	entity := r.PathValue("entity")
	row, err := s.getPrimary(r.Context(), "gcp_gcs_buckets", bucket)
	if err != nil {
		internalErr(w, "patch bucket acl: "+err.Error())
		return
	}
	if row == nil {
		notFound(w, fmt.Sprintf("bucket %s not found", bucket))
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		badRequest(w, "invalid JSON body: "+err.Error())
		return
	}
	role := strOr(body, "role", "READER")
	attrs := decodeAttrs(row.Attributes)
	acl, _ := attrs["acl"].([]any)
	entry := map[string]any{"entity": entity, "role": role, "kind": "storage#bucketAccessControl"}
	replaced := false
	for i, e := range acl {
		if em, ok := e.(map[string]any); ok && str(em, "entity") == entity {
			acl[i] = entry
			replaced = true
		}
	}
	if !replaced {
		acl = append(acl, entry)
	}
	attrs["acl"] = acl
	attrs["updated"] = s.now(r.Context())
	if err := s.putPrimary(r.Context(), "gcp_gcs_buckets", bucket, row.Region, mustJSON(attrs), nil, nil); err != nil {
		internalErr(w, "patch bucket acl: "+err.Error())
		return
	}
	s.register(r.Context(), "storage", "bucket", bucket, row.Region, attrs)
	writeJSON(w, http.StatusOK, entry)
}

// --- objects ---

type objectRecord struct {
	Bucket      string
	Name        string
	ContentType string
	Size        int64
	MD5         string
	Content     []byte
	Metadata    map[string]any
	CreatedAt   string
	UpdatedAt   string
}

func (s *storageService) getObjectRow(ctx context.Context, bucket, name string) (*objectRecord, error) {
	row := s.store().DB().QueryRow(s.store().Rebind(
		`SELECT bucket, name, content_type, size, md5, content, metadata, created_at, updated_at
		 FROM gcp_gcs_objects WHERE workspace = ? AND bucket = ? AND name = ?`), workspacectx.From(ctx), bucket, name)
	var o objectRecord
	var meta string
	err := row.Scan(&o.Bucket, &o.Name, &o.ContentType, &o.Size, &o.MD5, &o.Content, &meta, &o.CreatedAt, &o.UpdatedAt)
	if err != nil {
		return nil, err
	}
	o.Metadata = decodeAttrs(meta)
	return &o, nil
}

func (s *storageService) putObjectRow(ctx context.Context, o *objectRecord) error {
	_, err := s.store().DB().Exec(s.store().Rebind(
		`INSERT INTO gcp_gcs_objects(workspace, bucket, name, content_type, size, md5, content, metadata, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(workspace, bucket, name) DO UPDATE SET content_type=excluded.content_type,
		 size=excluded.size, md5=excluded.md5, content=excluded.content,
		 metadata=excluded.metadata, updated_at=excluded.updated_at`),
		workspacectx.From(ctx), o.Bucket, o.Name, o.ContentType, o.Size, o.MD5, o.Content, mustJSON(o.Metadata), o.CreatedAt, o.UpdatedAt)
	return err
}

// objectJSON renders the storage#object metadata resource.
func objectJSON(o *objectRecord) map[string]any {
	id := fmt.Sprintf("%s/%s/%d", o.Bucket, o.Name, 1)
	return map[string]any{
		"kind":           "storage#object",
		"id":             id,
		"selfLink":       fmt.Sprintf("/storage/v1/b/%s/o/%s", o.Bucket, o.Name),
		"mediaLink":      fmt.Sprintf("/storage/v1/b/%s/o/%s?alt=media", o.Bucket, o.Name),
		"bucket":         o.Bucket,
		"name":           o.Name,
		"size":           fmt.Sprintf("%d", o.Size),
		"md5Hash":        o.MD5,
		"contentType":    o.ContentType,
		"metadata":       o.Metadata,
		"generation":     "1",
		"metageneration": "1",
		"timeCreated":    o.CreatedAt,
		"updated":        o.UpdatedAt,
	}
}

// uploadObject handles POST /upload/storage/v1/b/{bucket}/o with
// uploadType=media or uploadType=multipart.
func (s *storageService) uploadObject(w http.ResponseWriter, r *http.Request) {
	bucket := r.PathValue("bucket")
	brow, err := s.getPrimary(r.Context(), "gcp_gcs_buckets", bucket)
	if err != nil {
		internalErr(w, "upload: "+err.Error())
		return
	}
	if brow == nil {
		notFound(w, fmt.Sprintf("bucket %s not found", bucket))
		return
	}
	q := r.URL.Query()
	uploadType := q.Get("uploadType")
	var name, contentType string
	var meta map[string]any
	var content []byte

	switch uploadType {
	case "media", "":
		name = q.Get("name")
		contentType = r.Header.Get("Content-Type")
		content, err = io.ReadAll(io.LimitReader(r.Body, 512<<20))
		if err != nil {
			badRequest(w, "read media body: "+err.Error())
			return
		}
	case "multipart", "multipart/related":
		ct := r.Header.Get("Content-Type")
		_, params, perr := mime.ParseMediaType(ct)
		if perr != nil || params["boundary"] == "" {
			badRequest(w, "multipart upload requires a boundary")
			return
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			part, perr := mr.NextPart()
			if perr == io.EOF {
				break
			}
			if perr != nil {
				badRequest(w, "read multipart: "+perr.Error())
				return
			}
			data, _ := io.ReadAll(io.LimitReader(part, 512<<20))
			pct := part.Header.Get("Content-Type")
			if strings.HasPrefix(pct, "application/json") && meta == nil {
				meta = decodeAttrs(string(data))
				name = str(meta, "name")
				contentType = str(meta, "contentType")
			} else {
				content = data
				if contentType == "" {
					contentType = pct
				}
			}
			part.Close()
		}
	default:
		badRequest(w, "unsupported uploadType: "+uploadType)
		return
	}
	if name == "" {
		badRequest(w, "object name is required (query param or multipart metadata)")
		return
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if meta == nil {
		meta = map[string]any{}
	}
	s.finishUpload(r.Context(), w, bucket, name, contentType, content, obj(meta, "metadata"))
}

// finishUpload stores an object and writes the storage#object response.
func (s *storageService) finishUpload(ctx context.Context, w http.ResponseWriter, bucket, name, contentType string, content []byte, meta map[string]any) {
	now := s.now(ctx)
	created := now
	if old, err := s.getObjectRow(ctx, bucket, name); err == nil && old != nil {
		created = old.CreatedAt
	}
	rec := &objectRecord{
		Bucket:      bucket,
		Name:        name,
		ContentType: contentType,
		Size:        int64(len(content)),
		MD5:         md5b64(content),
		Content:     content,
		Metadata:    meta,
		CreatedAt:   created,
		UpdatedAt:   now,
	}
	if err := s.putObjectRow(ctx, rec); err != nil {
		internalErr(w, "store object: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, objectJSON(rec))
}

func (s *storageService) listObjects(w http.ResponseWriter, r *http.Request) {
	bucket := r.PathValue("bucket")
	if row, _ := s.getPrimary(r.Context(), "gcp_gcs_buckets", bucket); row == nil {
		notFound(w, fmt.Sprintf("bucket %s not found", bucket))
		return
	}
	prefix := r.URL.Query().Get("prefix")
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT bucket, name, content_type, size, md5, content, metadata, created_at, updated_at
		 FROM gcp_gcs_objects WHERE workspace = ? AND bucket = ? ORDER BY name`), workspacectx.From(r.Context()), bucket)
	if err != nil {
		internalErr(w, "list objects: "+err.Error())
		return
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var o objectRecord
		var meta string
		if err := rows.Scan(&o.Bucket, &o.Name, &o.ContentType, &o.Size, &o.MD5, &o.Content, &meta, &o.CreatedAt, &o.UpdatedAt); err != nil {
			internalErr(w, "list objects: "+err.Error())
			return
		}
		if prefix != "" && !strings.HasPrefix(o.Name, prefix) {
			continue
		}
		o.Metadata = decodeAttrs(meta)
		items = append(items, objectJSON(&o))
	}
	writeJSON(w, http.StatusOK, map[string]any{"kind": "storage#objects", "items": items})
}

// getObject serves object metadata, or the raw content with alt=media.
func (s *storageService) getObject(w http.ResponseWriter, r *http.Request) {
	bucket, name := r.PathValue("bucket"), r.PathValue("object")
	o, err := s.getObjectRow(r.Context(), bucket, name)
	if err != nil || o == nil {
		notFound(w, fmt.Sprintf("object %s/%s not found", bucket, name))
		return
	}
	if r.URL.Query().Get("alt") == "media" {
		s.serveContent(w, o)
		return
	}
	writeJSON(w, http.StatusOK, objectJSON(o))
}

func (s *storageService) serveContent(w http.ResponseWriter, o *objectRecord) {
	w.Header().Set("Content-Type", o.ContentType)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", o.Size))
	w.Header().Set("ETag", fmt.Sprintf("%q", o.MD5))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(o.Content)
}

func (s *storageService) deleteObject(w http.ResponseWriter, r *http.Request) {
	s.deleteObjectNamed(r.Context(), w, r.PathValue("bucket"), r.PathValue("object"))
}

func (s *storageService) deleteObjectSigned(w http.ResponseWriter, r *http.Request) {
	s.deleteObjectNamed(r.Context(), w, r.PathValue("bucket"), r.PathValue("object"))
}

func (s *storageService) deleteObjectNamed(ctx context.Context, w http.ResponseWriter, bucket, name string) {
	res, err := s.store().DB().Exec(s.store().Rebind(
		`DELETE FROM gcp_gcs_objects WHERE workspace = ? AND bucket = ? AND name = ?`), workspacectx.From(ctx), bucket, name)
	if err != nil {
		internalErr(w, "delete object: "+err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		notFound(w, fmt.Sprintf("object %s/%s not found", bucket, name))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- signed URLs / path-style access (/{bucket}/{object}?X-Goog-...) ---
// Signatures are accepted without validation (SPEC §7).

func (s *storageService) signedGet(w http.ResponseWriter, r *http.Request) {
	bucket, name := r.PathValue("bucket"), r.PathValue("object")
	o, err := s.getObjectRow(r.Context(), bucket, name)
	if err != nil || o == nil {
		notFound(w, fmt.Sprintf("object %s/%s not found", bucket, name))
		return
	}
	s.serveContent(w, o)
}

func (s *storageService) signedPut(w http.ResponseWriter, r *http.Request) {
	bucket, name := r.PathValue("bucket"), r.PathValue("object")
	if row, _ := s.getPrimary(r.Context(), "gcp_gcs_buckets", bucket); row == nil {
		notFound(w, fmt.Sprintf("bucket %s not found", bucket))
		return
	}
	content, err := io.ReadAll(io.LimitReader(r.Body, 512<<20))
	if err != nil {
		badRequest(w, "read body: "+err.Error())
		return
	}
	ct := r.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/octet-stream"
	}
	s.finishUpload(r.Context(), w, bucket, name, ct, content, map[string]any{})
}
