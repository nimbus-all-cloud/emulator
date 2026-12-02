package aws

// S3 object-level operations: put/get/head/delete, ListObjectsV2/V1,
// multipart uploads, versioning and DeleteObjects.

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type s3Object struct {
	Bucket, Key, VersionID string
	Data                   []byte
	Size                   int64
	ETag, ContentType      string
	IsDeleteMarker         bool
	CreatedAt              string
}

// --- object dispatch ---

func (s *s3Service) serveObject(w http.ResponseWriter, r *http.Request, bucket, key string, q url.Values) {
	has := func(k string) bool { _, ok := q[k]; return ok }
	uploadID := q.Get("uploadId")
	switch r.Method {
	case http.MethodPut:
		switch {
		case uploadID != "" && q.Get("partNumber") != "":
			s.uploadPart(w, r, bucket, key, uploadID, q.Get("partNumber"))
		case has("acl"):
			s.putObjectACL(w, r, bucket, key)
		default:
			s.putObject(w, r, bucket, key)
		}
	case http.MethodGet:
		if uploadID != "" {
			s.listParts(r.Context(), w, bucket, key, uploadID)
			return
		}
		s.getObject(r.Context(), w, bucket, key, q.Get("versionId"), false)
	case http.MethodHead:
		s.getObject(r.Context(), w, bucket, key, q.Get("versionId"), true)
	case http.MethodPost:
		switch {
		case has("uploads"):
			s.createMultipartUpload(w, r, bucket, key)
		case uploadID != "":
			s.completeMultipartUpload(w, r, bucket, key, uploadID)
		default:
			s3Error(w, http.StatusNotImplemented, "NotImplemented", "object operation not implemented", "/"+bucket+"/"+key)
		}
	case http.MethodDelete:
		if uploadID != "" {
			s.abortMultipartUpload(r.Context(), w, bucket, uploadID)
			return
		}
		s.deleteObject(r.Context(), w, bucket, key, q.Get("versionId"))
	default:
		s3Error(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "method not supported", "/"+bucket+"/"+key)
	}
}

// --- versioning-aware object storage ---

func (s *s3Service) putObjectVersion(ctx context.Context, o *s3Object) error {
	attrs := s.bucketAttrs(ctx, o.Bucket)
	versioning := attrs.Versioning == "Enabled"
	if versioning && o.VersionID == "" && !o.IsDeleteMarker {
		o.VersionID = uuid4()
	}
	o.ETag = md5hex(o.Data)
	o.Size = int64(len(o.Data))
	o.CreatedAt = s.nowTS(ctx)
	marker := 0
	if o.IsDeleteMarker {
		marker = 1
		o.Data = nil
		o.Size = 0
		o.ETag = ""
	}
	if !versioning && !o.IsDeleteMarker {
		// Unversioned: collapse all prior rows for the key.
		s.store().DB().Exec(s.store().Rebind(
			`DELETE FROM aws_s3_objects WHERE workspace = ? AND bucket = ? AND key = ?`), workspacectx.From(ctx), o.Bucket, o.Key)
	}
	_, err := s.store().DB().Exec(s.store().Rebind(
		`INSERT INTO aws_s3_objects (workspace, bucket, key, version_id, data, size, etag, content_type, metadata, is_delete_marker, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, '{}', ?, ?, ?)
		 ON CONFLICT(workspace, bucket, key, version_id) DO UPDATE SET
			data=excluded.data, size=excluded.size, etag=excluded.etag,
			content_type=excluded.content_type, is_delete_marker=excluded.is_delete_marker,
			updated_at=excluded.updated_at`),
		workspacectx.From(ctx), o.Bucket, o.Key, o.VersionID, o.Data, o.Size, o.ETag, o.ContentType, marker, o.CreatedAt, o.CreatedAt)
	return err
}

// latestObject returns the newest row (by insertion order) for a key.
func (s *s3Service) latestObject(ctx context.Context, bucket, key string) (*s3Object, error) {
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT version_id, data, size, etag, content_type, is_delete_marker, COALESCE(created_at,'')
		 FROM aws_s3_objects WHERE workspace = ? AND bucket = ? AND key = ? ORDER BY created_at DESC`), workspacectx.From(ctx), bucket, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*s3Object
	for rows.Next() {
		o := &s3Object{Bucket: bucket, Key: key}
		var marker int
		if err := rows.Scan(&o.VersionID, &o.Data, &o.Size, &o.ETag, &o.ContentType, &marker, &o.CreatedAt); err != nil {
			return nil, err
		}
		o.IsDeleteMarker = marker != 0
		out = append(out, o)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out[0], nil
}

func (s *s3Service) objectVersion(ctx context.Context, bucket, key, versionID string) (*s3Object, error) {
	row := s.store().DB().QueryRow(s.store().Rebind(
		`SELECT data, size, etag, content_type, is_delete_marker, COALESCE(created_at,'')
		 FROM aws_s3_objects WHERE workspace = ? AND bucket = ? AND key = ? AND version_id = ?`), workspacectx.From(ctx), bucket, key, versionID)
	o := &s3Object{Bucket: bucket, Key: key, VersionID: versionID}
	var marker int
	err := row.Scan(&o.Data, &o.Size, &o.ETag, &o.ContentType, &marker, &o.CreatedAt)
	if err != nil {
		return nil, nil
	}
	o.IsDeleteMarker = marker != 0
	return o, nil
}

func (s *s3Service) putObject(w http.ResponseWriter, r *http.Request, bucket, key string) {
	if !s.bucketExists(r.Context(), bucket) {
		s3Error(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist", "/"+bucket)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 512<<20))
	if err != nil {
		s3Error(w, http.StatusInternalServerError, "InternalError", err.Error(), "/"+bucket+"/"+key)
		return
	}
	ct := r.Header.Get("Content-Type")
	if ct == "" {
		ct = "binary/octet-stream"
	}
	o := &s3Object{Bucket: bucket, Key: key, Data: data, ContentType: ct}
	if err := s.putObjectVersion(r.Context(), o); err != nil {
		s3Error(w, http.StatusInternalServerError, "InternalError", err.Error(), "/"+bucket+"/"+key)
		return
	}
	w.Header().Set("ETag", `"`+o.ETag+`"`)
	if o.VersionID != "" {
		w.Header().Set("x-amz-version-id", o.VersionID)
	}
	w.WriteHeader(http.StatusOK)
}

func (s *s3Service) getObject(ctx context.Context, w http.ResponseWriter, bucket, key, versionID string, head bool) {
	if !s.bucketExists(ctx, bucket) {
		s3Error(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist", "/"+bucket)
		return
	}
	var o *s3Object
	var err error
	if versionID != "" {
		o, err = s.objectVersion(ctx, bucket, key, versionID)
	} else {
		o, err = s.latestObject(ctx, bucket, key)
	}
	if err != nil {
		s3Error(w, http.StatusInternalServerError, "InternalError", err.Error(), "/"+bucket+"/"+key)
		return
	}
	if o == nil || o.IsDeleteMarker {
		s3Error(w, http.StatusNotFound, "NoSuchKey", "The specified key does not exist.", "/"+bucket+"/"+key)
		return
	}
	w.Header().Set("ETag", `"`+o.ETag+`"`)
	w.Header().Set("Content-Type", o.ContentType)
	w.Header().Set("Content-Length", strconv.FormatInt(o.Size, 10))
	w.Header().Set("Last-Modified", s3HTTPTime(o.CreatedAt))
	if o.VersionID != "" {
		w.Header().Set("x-amz-version-id", o.VersionID)
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.WriteHeader(http.StatusOK)
	if !head {
		w.Write(o.Data)
	}
}

func s3HTTPTime(ts string) string {
	if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
		return t.UTC().Format(http.TimeFormat)
	}
	return time.Now().UTC().Format(http.TimeFormat)
}

func (s *s3Service) deleteObject(ctx context.Context, w http.ResponseWriter, bucket, key, versionID string) {
	if !s.bucketExists(ctx, bucket) {
		s3Error(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist", "/"+bucket)
		return
	}
	attrs := s.bucketAttrs(ctx, bucket)
	if versionID != "" {
		s.store().DB().Exec(s.store().Rebind(
			`DELETE FROM aws_s3_objects WHERE workspace = ? AND bucket = ? AND key = ? AND version_id = ?`), workspacectx.From(ctx), bucket, key, versionID)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if attrs.Versioning == "Enabled" {
		marker := &s3Object{Bucket: bucket, Key: key, VersionID: uuid4(), IsDeleteMarker: true}
		marker.CreatedAt = s.nowTS(ctx)
		s.store().DB().Exec(s.store().Rebind(
			`INSERT INTO aws_s3_objects (workspace, bucket, key, version_id, data, size, etag, content_type, metadata, is_delete_marker, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, 0, '', '', '{}', 1, ?, ?)`),
			workspacectx.From(ctx), bucket, key, marker.VersionID, []byte{}, marker.CreatedAt, marker.CreatedAt)
		w.Header().Set("x-amz-delete-marker", "true")
		w.Header().Set("x-amz-version-id", marker.VersionID)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.store().DB().Exec(s.store().Rebind(
		`DELETE FROM aws_s3_objects WHERE workspace = ? AND bucket = ? AND key = ?`), workspacectx.From(ctx), bucket, key)
	w.WriteHeader(http.StatusNoContent)
}

func (s *s3Service) putObjectACL(w http.ResponseWriter, r *http.Request, bucket, key string) {
	if o, _ := s.latestObject(r.Context(), bucket, key); o == nil {
		s3Error(w, http.StatusNotFound, "NoSuchKey", "The specified key does not exist.", "/"+bucket+"/"+key)
		return
	}
	acl := r.Header.Get("X-Amz-Acl")
	if acl == "" {
		acl = "private"
	}
	s.store().DB().Exec(s.store().Rebind(
		`UPDATE aws_s3_objects SET metadata = ?, updated_at = ? WHERE workspace = ? AND bucket = ? AND key = ?`),
		`{"acl":`+strconv.Quote(acl)+`}`, s.nowTS(r.Context()), workspacectx.From(r.Context()), bucket, key)
	w.WriteHeader(http.StatusOK)
}

// --- listing ---

type s3ListEntry struct {
	Key, ETag, LastModified string
	Size                    int64
	IsDeleteMarker          bool
	VersionID               string
}

// currentVersions returns the latest non-delete-marker row per key.
func (s *s3Service) currentVersions(ctx context.Context, bucket string) ([]s3ListEntry, error) {
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT key, etag, size, COALESCE(created_at,''), is_delete_marker FROM aws_s3_objects
		 WHERE workspace = ? AND bucket = ? ORDER BY key, created_at DESC`), workspacectx.From(ctx), bucket)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	var out []s3ListEntry
	for rows.Next() {
		var e s3ListEntry
		var marker int
		if err := rows.Scan(&e.Key, &e.ETag, &e.Size, &e.LastModified, &marker); err != nil {
			return nil, err
		}
		if seen[e.Key] {
			continue
		}
		seen[e.Key] = true
		if marker != 0 {
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, rows.Err()
}

func (s *s3Service) listObjects(ctx context.Context, w http.ResponseWriter, bucket string, q url.Values) {
	v2 := q.Get("list-type") == "2"
	prefix := q.Get("prefix")
	delimiter := q.Get("delimiter")
	maxKeys, _ := strconv.Atoi(q.Get("max-keys"))
	if maxKeys <= 0 || maxKeys > 1000 {
		maxKeys = 1000
	}
	startAfter := q.Get("start-after")
	if !v2 {
		startAfter = q.Get("marker")
	}
	if tok := q.Get("continuation-token"); tok != "" {
		startAfter = tok
	}

	entries, err := s.currentVersions(ctx, bucket)
	if err != nil {
		s3Error(w, http.StatusInternalServerError, "InternalError", err.Error(), "/"+bucket)
		return
	}
	var contents []s3ListEntry
	common := map[string]bool{}
	for _, e := range entries {
		if prefix != "" && !strings.HasPrefix(e.Key, prefix) {
			continue
		}
		if startAfter != "" && e.Key <= startAfter {
			continue
		}
		if delimiter != "" {
			rest := strings.TrimPrefix(e.Key, prefix)
			if i := strings.Index(rest, delimiter); i >= 0 {
				common[prefix+rest[:i+len(delimiter)]] = true
				continue
			}
		}
		contents = append(contents, e)
	}
	truncated := false
	nextToken := ""
	if len(contents) > maxKeys {
		truncated = true
		nextToken = contents[maxKeys-1].Key
		contents = contents[:maxKeys]
	}

	var b strings.Builder
	b.WriteString(xmlDecl)
	b.WriteString(`<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
	fmt.Fprintf(&b, `<Name>%s</Name><Prefix>%s</Prefix>`, xmlEsc(bucket), xmlEsc(prefix))
	if v2 {
		fmt.Fprintf(&b, `<KeyCount>%d</KeyCount><MaxKeys>%d</MaxKeys>`, len(contents), maxKeys)
	} else {
		fmt.Fprintf(&b, `<Marker></Marker><MaxKeys>%d</MaxKeys>`, maxKeys)
	}
	fmt.Fprintf(&b, `<IsTruncated>%t</IsTruncated>`, truncated)
	for _, e := range contents {
		fmt.Fprintf(&b, `<Contents><Key>%s</Key><LastModified>%s</LastModified><ETag>&#34;%s&#34;</ETag><Size>%d</Size><StorageClass>STANDARD</StorageClass></Contents>`,
			xmlEsc(e.Key), xmlEsc(e.LastModified), xmlEsc(e.ETag), e.Size)
	}
	var prefixes []string
	for p := range common {
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	for _, p := range prefixes {
		fmt.Fprintf(&b, `<CommonPrefixes><Prefix>%s</Prefix></CommonPrefixes>`, xmlEsc(p))
	}
	if v2 && truncated {
		fmt.Fprintf(&b, `<NextContinuationToken>%s</NextContinuationToken>`, xmlEsc(nextToken))
	}
	b.WriteString(`</ListBucketResult>`)
	w.Header().Set("Content-Type", "application/xml")
	io.WriteString(w, b.String())
}

func (s *s3Service) listObjectVersions(ctx context.Context, w http.ResponseWriter, bucket string, q url.Values) {
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT key, version_id, etag, size, is_delete_marker, COALESCE(created_at,'')
		 FROM aws_s3_objects WHERE workspace = ? AND bucket = ? ORDER BY key, created_at DESC`), workspacectx.From(ctx), bucket)
	if err != nil {
		s3Error(w, http.StatusInternalServerError, "InternalError", err.Error(), "/"+bucket)
		return
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString(xmlDecl)
	fmt.Fprintf(&b, `<ListVersionsResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>%s</Name>`, xmlEsc(bucket))
	latest := map[string]bool{}
	for rows.Next() {
		var key, vid, etag, created string
		var size int64
		var marker int
		rows.Scan(&key, &vid, &etag, &size, &marker, &created)
		isLatest := !latest[key]
		latest[key] = true
		if marker != 0 {
			fmt.Fprintf(&b, `<DeleteMarker><Key>%s</Key><VersionId>%s</VersionId><IsLatest>%t</IsLatest><LastModified>%s</LastModified></DeleteMarker>`,
				xmlEsc(key), xmlEsc(vid), isLatest, xmlEsc(created))
			continue
		}
		fmt.Fprintf(&b, `<Version><Key>%s</Key><VersionId>%s</VersionId><IsLatest>%t</IsLatest><LastModified>%s</LastModified><ETag>&#34;%s&#34;</ETag><Size>%d</Size><StorageClass>STANDARD</StorageClass></Version>`,
			xmlEsc(key), xmlEsc(vid), isLatest, xmlEsc(created), xmlEsc(etag), size)
	}
	b.WriteString(`</ListVersionsResult>`)
	w.Header().Set("Content-Type", "application/xml")
	io.WriteString(w, b.String())
}

// --- DeleteObjects (POST ?delete) ---

type deleteObjectsReq struct {
	XMLName xml.Name `xml:"Delete"`
	Objects []struct {
		Key       string `xml:"Key"`
		VersionID string `xml:"VersionId"`
	} `xml:"Object"`
}

func (s *s3Service) deleteObjects(w http.ResponseWriter, r *http.Request, bucket string) {
	var req deleteObjectsReq
	body, _ := io.ReadAll(r.Body)
	xml.Unmarshal(body, &req)
	var b strings.Builder
	b.WriteString(xmlDecl)
	b.WriteString(`<DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
	for _, o := range req.Objects {
		if o.VersionID != "" {
			s.store().DB().Exec(s.store().Rebind(
				`DELETE FROM aws_s3_objects WHERE workspace = ? AND bucket = ? AND key = ? AND version_id = ?`), workspacectx.From(r.Context()), bucket, o.Key, o.VersionID)
		} else {
			s.store().DB().Exec(s.store().Rebind(
				`DELETE FROM aws_s3_objects WHERE workspace = ? AND bucket = ? AND key = ?`), workspacectx.From(r.Context()), bucket, o.Key)
		}
		fmt.Fprintf(&b, `<Deleted><Key>%s</Key></Deleted>`, xmlEsc(o.Key))
	}
	b.WriteString(`</DeleteResult>`)
	w.Header().Set("Content-Type", "application/xml")
	io.WriteString(w, b.String())
}
