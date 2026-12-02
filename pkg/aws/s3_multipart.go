package aws

// S3 multipart upload operations (SPEC §5): Create, UploadPart, ListParts,
// Complete, Abort, ListMultipartUploads.

import (
	"context"
	"crypto/md5"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

func (s *s3Service) createMultipartUpload(w http.ResponseWriter, r *http.Request, bucket, key string) {
	if !s.bucketExists(r.Context(), bucket) {
		s3Error(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist", "/"+bucket)
		return
	}
	ct := r.Header.Get("Content-Type")
	if ct == "" {
		ct = "binary/octet-stream"
	}
	uploadID := randHex(16)
	_, err := s.store().DB().Exec(s.store().Rebind(
		`INSERT INTO aws_s3_uploads (workspace, upload_id, bucket, key, content_type, metadata, created_at) VALUES (?, ?, ?, ?, ?, '{}', ?)`),
		workspacectx.From(r.Context()), uploadID, bucket, key, ct, s.nowTS(r.Context()))
	if err != nil {
		s3Error(w, http.StatusInternalServerError, "InternalError", err.Error(), "/"+bucket+"/"+key)
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprintf(w, "%s<InitiateMultipartUploadResult xmlns=\"http://s3.amazonaws.com/doc/2006-03-01/\">"+
		`<Bucket>%s</Bucket><Key>%s</Key><UploadId>%s</UploadId></InitiateMultipartUploadResult>`,
		xmlDecl, xmlEsc(bucket), xmlEsc(key), xmlEsc(uploadID))
}

func (s *s3Service) uploadPart(w http.ResponseWriter, r *http.Request, bucket, key, uploadID, partNumber string) {
	n, err := strconv.Atoi(partNumber)
	if err != nil || n < 1 || n > 10000 {
		s3Error(w, http.StatusBadRequest, "InvalidArgument", "Part number must be an integer between 1 and 10000", "/"+bucket+"/"+key)
		return
	}
	if !s.uploadExists(r.Context(), uploadID) {
		s3Error(w, http.StatusNotFound, "NoSuchUpload", "The specified upload does not exist.", "/"+bucket+"/"+key)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 512<<20))
	if err != nil {
		s3Error(w, http.StatusInternalServerError, "InternalError", err.Error(), "/"+bucket+"/"+key)
		return
	}
	etag := md5hex(data)
	_, err = s.store().DB().Exec(s.store().Rebind(
		`INSERT INTO aws_s3_parts (workspace, upload_id, part_number, data, etag, size) VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(workspace, upload_id, part_number) DO UPDATE SET data=excluded.data, etag=excluded.etag, size=excluded.size`),
		workspacectx.From(r.Context()), uploadID, n, data, etag, len(data))
	if err != nil {
		s3Error(w, http.StatusInternalServerError, "InternalError", err.Error(), "/"+bucket+"/"+key)
		return
	}
	w.Header().Set("ETag", `"`+etag+`"`)
	w.WriteHeader(http.StatusOK)
}

func (s *s3Service) uploadExists(ctx context.Context, uploadID string) bool {
	var n int
	s.store().DB().QueryRow(s.store().Rebind(
		`SELECT COUNT(*) FROM aws_s3_uploads WHERE workspace = ? AND upload_id = ?`), workspacectx.From(ctx), uploadID).Scan(&n)
	return n > 0
}

type completeReq struct {
	XMLName xml.Name `xml:"CompleteMultipartUpload"`
	Parts   []struct {
		PartNumber int    `xml:"PartNumber"`
		ETag       string `xml:"ETag"`
	} `xml:"Part"`
}

func (s *s3Service) completeMultipartUpload(w http.ResponseWriter, r *http.Request, bucket, key, uploadID string) {
	if !s.uploadExists(r.Context(), uploadID) {
		s3Error(w, http.StatusNotFound, "NoSuchUpload", "The specified upload does not exist.", "/"+bucket+"/"+key)
		return
	}
	var req completeReq
	body, _ := io.ReadAll(r.Body)
	if err := xml.Unmarshal(body, &req); err != nil || len(req.Parts) == 0 {
		s3Error(w, http.StatusBadRequest, "MalformedXML", "The XML you provided was not well-formed", "/"+bucket+"/"+key)
		return
	}
	// Concatenate parts in the order given by the request.
	var combined []byte
	var hashes []byte
	var ct string
	s.store().DB().QueryRow(s.store().Rebind(
		`SELECT content_type FROM aws_s3_uploads WHERE workspace = ? AND upload_id = ?`), workspacectx.From(r.Context()), uploadID).Scan(&ct)
	for _, p := range req.Parts {
		row := s.store().DB().QueryRow(s.store().Rebind(
			`SELECT data FROM aws_s3_parts WHERE workspace = ? AND upload_id = ? AND part_number = ?`), workspacectx.From(r.Context()), uploadID, p.PartNumber)
		var data []byte
		if err := row.Scan(&data); err != nil {
			s3Error(w, http.StatusBadRequest, "InvalidPart", "One or more of the specified parts could not be found", "/"+bucket+"/"+key)
			return
		}
		combined = append(combined, data...)
		sum := md5.Sum(data)
		hashes = append(hashes, sum[:]...)
	}
	o := &s3Object{Bucket: bucket, Key: key, Data: combined, ContentType: ct}
	if err := s.putObjectVersion(r.Context(), o); err != nil {
		s3Error(w, http.StatusInternalServerError, "InternalError", err.Error(), "/"+bucket+"/"+key)
		return
	}
	mpSum := md5.Sum(hashes)
	o.ETag = fmt.Sprintf("%x-%d", mpSum, len(req.Parts))
	// Persist the multipart-style ETag on the object row.
	s.store().DB().Exec(s.store().Rebind(
		`UPDATE aws_s3_objects SET etag = ? WHERE workspace = ? AND bucket = ? AND key = ? AND version_id = ?`),
		o.ETag, workspacectx.From(r.Context()), bucket, key, o.VersionID)
	s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_s3_parts WHERE workspace = ? AND upload_id = ?`), workspacectx.From(r.Context()), uploadID)
	s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_s3_uploads WHERE workspace = ? AND upload_id = ?`), workspacectx.From(r.Context()), uploadID)
	w.Header().Set("Content-Type", "application/xml")
	fmt.Fprintf(w, "%s<CompleteMultipartUploadResult xmlns=\"http://s3.amazonaws.com/doc/2006-03-01/\">"+
		`<Location>http://s3.amazonaws.com/%s/%s</Location><Bucket>%s</Bucket><Key>%s</Key><ETag>&#34;%s&#34;</ETag></CompleteMultipartUploadResult>`,
		xmlDecl, xmlEsc(bucket), xmlEsc(key), xmlEsc(bucket), xmlEsc(key), xmlEsc(o.ETag))
}

func (s *s3Service) abortMultipartUpload(ctx context.Context, w http.ResponseWriter, bucket, uploadID string) {
	if !s.uploadExists(ctx, uploadID) {
		s3Error(w, http.StatusNotFound, "NoSuchUpload", "The specified upload does not exist.", "/"+bucket)
		return
	}
	s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_s3_parts WHERE workspace = ? AND upload_id = ?`), workspacectx.From(ctx), uploadID)
	s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_s3_uploads WHERE workspace = ? AND upload_id = ?`), workspacectx.From(ctx), uploadID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *s3Service) listParts(ctx context.Context, w http.ResponseWriter, bucket, key, uploadID string) {
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT part_number, etag, size FROM aws_s3_parts WHERE workspace = ? AND upload_id = ? ORDER BY part_number`), workspacectx.From(ctx), uploadID)
	if err != nil {
		s3Error(w, http.StatusInternalServerError, "InternalError", err.Error(), "/"+bucket+"/"+key)
		return
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString(xmlDecl)
	fmt.Fprintf(&b, `<ListPartsResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Bucket>%s</Bucket><Key>%s</Key><UploadId>%s</UploadId>`,
		xmlEsc(bucket), xmlEsc(key), xmlEsc(uploadID))
	for rows.Next() {
		var n, size int
		var etag string
		rows.Scan(&n, &etag, &size)
		fmt.Fprintf(&b, `<Part><PartNumber>%d</PartNumber><ETag>&#34;%s&#34;</ETag><Size>%d</Size></Part>`, n, xmlEsc(etag), size)
	}
	b.WriteString(`</ListPartsResult>`)
	w.Header().Set("Content-Type", "application/xml")
	io.WriteString(w, b.String())
}

func (s *s3Service) listMultipartUploads(ctx context.Context, w http.ResponseWriter, bucket string) {
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT upload_id, key, COALESCE(created_at,'') FROM aws_s3_uploads WHERE workspace = ? AND bucket = ? ORDER BY created_at`), workspacectx.From(ctx), bucket)
	if err != nil {
		s3Error(w, http.StatusInternalServerError, "InternalError", err.Error(), "/"+bucket)
		return
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString(xmlDecl)
	fmt.Fprintf(&b, `<ListMultipartUploadsResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Bucket>%s</Bucket>`, xmlEsc(bucket))
	for rows.Next() {
		var id, key, initiated string
		rows.Scan(&id, &key, &initiated)
		fmt.Fprintf(&b, `<Upload><Key>%s</Key><UploadId>%s</UploadId><Initiated>%s</Initiated><StorageClass>STANDARD</StorageClass></Upload>`,
			xmlEsc(key), xmlEsc(id), xmlEsc(initiated))
	}
	b.WriteString(`</ListMultipartUploadsResult>`)
	w.Header().Set("Content-Type", "application/xml")
	io.WriteString(w, b.String())
}
