package azure

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// blobService implements the Azure Blob Storage data plane (SPEC §6):
// path-style /{container}/{blob} with x-ms-* headers, ?restype=container and
// ?comp= variants (list, block, blocklist, metadata). Shared-key auth and SAS
// tokens are accepted and ignored (SPEC §3.4). Responses use the Azure
// Storage XML wire format.
type blobService struct {
	base
}

func (s *blobService) Name() string { return "blob" }

func (s *blobService) Migrations() []db.Migration { return blobMigrations(s.store()) }

func (s *blobService) RegisterHTTP(mux *http.ServeMux) {
	// Short wildcard names keep these catch-all patterns shorter than the
	// Key Vault ("/vaults/...") and ACR ("/acr/v1/...") data-plane patterns
	// so the gateway router always prefers the specific service.
	mux.HandleFunc("/{$}", s.account)
	mux.HandleFunc("/{a}", s.container)
	mux.HandleFunc("/{a}/{b...}", s.blob)
}

const azureBlobVersion = "2023-11-03"

// setMSHeaders emits the common x-ms-* response headers.
func setMSHeaders(w http.ResponseWriter) {
	w.Header().Set("x-ms-request-id", uuid())
	w.Header().Set("x-ms-version", azureBlobVersion)
	w.Header().Set("Date", nowUTC())
}

// ---- XML wire types ----

type storageErrorXML struct {
	XMLName xml.Name `xml:"Error"`
	Code    string   `xml:"Code"`
	Message string   `xml:"Message"`
}

func writeStorageError(w http.ResponseWriter, status int, code, msg string) {
	setMSHeaders(w)
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	out, _ := xml.Marshal(storageErrorXML{Code: code, Message: msg})
	_, _ = w.Write([]byte(xml.Header + string(out)))
}

func writeXML(w http.ResponseWriter, status int, v any) {
	setMSHeaders(w)
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	out, _ := xml.Marshal(v)
	_, _ = w.Write([]byte(xml.Header + string(out)))
}

type containerPropsXML struct {
	LastModified          string `xml:"Last-Modified"`
	Etag                  string `xml:"Etag"`
	LeaseStatus           string `xml:"LeaseStatus"`
	LeaseState            string `xml:"LeaseState"`
	HasImmutabilityPolicy bool   `xml:"HasImmutabilityPolicy"`
	HasLegalHold          bool   `xml:"HasLegalHold"`
}

type containerXML struct {
	Name       string            `xml:"Name"`
	Properties containerPropsXML `xml:"Properties"`
}

type containerEnumerationXML struct {
	XMLName         xml.Name       `xml:"EnumerationResults"`
	ServiceEndpoint string         `xml:"ServiceEndpoint,attr"`
	MaxResults      int            `xml:"MaxResults"`
	Containers      []containerXML `xml:"Containers>Container"`
	NextMarker      string         `xml:"NextMarker"`
}

type blobPropsXML struct {
	LastModified  string `xml:"Last-Modified"`
	Etag          string `xml:"Etag"`
	ContentLength int64  `xml:"Content-Length"`
	ContentType   string `xml:"Content-Type"`
	BlobType      string `xml:"BlobType"`
	LeaseStatus   string `xml:"LeaseStatus"`
	LeaseState    string `xml:"LeaseState"`
}

type blobItemXML struct {
	Name       string       `xml:"Name"`
	Properties blobPropsXML `xml:"Properties"`
}

type blobEnumerationXML struct {
	XMLName         xml.Name      `xml:"EnumerationResults"`
	ServiceEndpoint string        `xml:"ServiceEndpoint,attr"`
	ContainerName   string        `xml:"ContainerName,attr"`
	Prefix          string        `xml:"Prefix,omitempty"`
	MaxResults      int           `xml:"MaxResults"`
	Blobs           []blobItemXML `xml:"Blobs>Blob"`
	NextMarker      string        `xml:"NextMarker"`
}

type blockListCommitXML struct {
	XMLName     xml.Name `xml:"BlockList"`
	Latest      []string `xml:"Latest"`
	Uncommitted []string `xml:"Uncommitted"`
	Committed   []string `xml:"Committed"`
}

type blockXML struct {
	Name string `xml:"Name"`
	Size int64  `xml:"Size"`
}

type blockListXML struct {
	XMLName           xml.Name   `xml:"BlockList"`
	CommittedBlocks   []blockXML `xml:"CommittedBlocks>Block"`
	UncommittedBlocks []blockXML `xml:"UncommittedBlocks>Block"`
}

// ---- handlers ----

func (s *blobService) serviceEndpoint(r *http.Request) string {
	return "http://" + r.Host
}

// account handles GET / (List Containers, comp=list).
func (s *blobService) account(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeStorageError(w, http.StatusMethodNotAllowed, "UnsupportedHttpVerb",
			"The resource doesn't support specified Http Verb.")
		return
	}
	rows, err := queryAttrsRows(r.Context(), s.store(),
		`SELECT name, region, '' AS resource_group, attributes FROM azure_blob_containers WHERE workspace = ? ORDER BY name`,
		workspacectx.From(r.Context()))
	if err != nil {
		writeStorageError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	enum := containerEnumerationXML{
		ServiceEndpoint: s.serviceEndpoint(r),
		MaxResults:      5000,
		Containers:      []containerXML{},
		NextMarker:      "",
	}
	for _, row := range rows {
		attrs := decodeAttrs(row.attrs)
		props := obj(attrs, "properties")
		enum.Containers = append(enum.Containers, containerXML{
			Name: row.name,
			Properties: containerPropsXML{
				LastModified: strOr(props, "lastModified", s.now(r.Context())),
				Etag:         strOr(props, "etag", newETag()),
				LeaseStatus:  "unlocked",
				LeaseState:   "available",
			},
		})
	}
	writeXML(w, http.StatusOK, enum)
}

// container dispatches /{container} operations by method and query.
func (s *blobService) container(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("a")
	switch r.Method {
	case http.MethodPut:
		s.putContainer(w, r, name)
	case http.MethodGet:
		s.getContainer(w, r, name)
	case http.MethodHead:
		s.headContainer(w, r, name)
	case http.MethodDelete:
		s.deleteContainer(w, r, name)
	default:
		writeStorageError(w, http.StatusMethodNotAllowed, "UnsupportedHttpVerb",
			"The resource doesn't support specified Http Verb.")
	}
}

func (s *blobService) containerRow(r *http.Request, name string) (attrsRow, error) {
	return getAttrsRow(r.Context(), s.store(),
		`SELECT name, region, '' AS resource_group, attributes FROM azure_blob_containers WHERE workspace = ? AND name = ?`,
		workspacectx.From(r.Context()), name)
}

func (s *blobService) putContainer(w http.ResponseWriter, r *http.Request, name string) {
	st := s.store()
	now := s.now(r.Context())
	created := now
	exists := false
	if row, err := s.containerRow(r, name); err == nil {
		exists = true
		created = strOr(decodeAttrs(row.attrs), "createdAt", now)
	}
	metadata := map[string]string{}
	for k := range r.Header {
		if strings.HasPrefix(strings.ToLower(k), "x-ms-meta-") {
			metadata[strings.ToLower(k)[len("x-ms-meta-"):]] = r.Header.Get(k)
		}
	}
	etag := newETag()
	attrs := map[string]any{
		"name":      name,
		"createdAt": created,
		"properties": map[string]any{
			"etag":                  etag,
			"lastModified":          now,
			"hasImmutabilityPolicy": false,
			"hasLegalHold":          false,
		},
		"metadata": metadata,
	}
	attrsJSON := mustJSON(attrs)
	if _, err := st.DB().Exec(st.Rebind(
		`INSERT INTO azure_blob_containers(workspace, name, region, attributes, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(workspace, name) DO UPDATE SET attributes=excluded.attributes, updated_at=excluded.updated_at`),
		workspacectx.From(r.Context()), name, "", attrsJSON, created, now); err != nil {
		writeStorageError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	if err := st.RegisterResourceContext(r.Context(), db.Resource{
		Provider: "azure", Service: "blob", Type: "container",
		Name: name, Attributes: attrsJSON,
	}); err != nil {
		compensateRejectedResource(r.Context(), st, "azure_blob_containers", name, s.log())
		s.log().Warn("azure: register container failed", "container", name, "err", err)
	}
	setMSHeaders(w)
	w.Header().Set("ETag", etag)
	w.Header().Set("Last-Modified", now)
	status := http.StatusCreated
	if exists {
		status = http.StatusOK
	}
	w.WriteHeader(status)
}

func (s *blobService) getContainer(w http.ResponseWriter, r *http.Request, name string) {
	row, err := s.containerRow(r, name)
	if err != nil {
		writeStorageError(w, http.StatusNotFound, "ContainerNotFound",
			"The specified container does not exist.")
		return
	}
	if r.URL.Query().Get("comp") != "list" {
		// Get Container Properties: headers only.
		attrs := decodeAttrs(row.attrs)
		props := obj(attrs, "properties")
		setMSHeaders(w)
		w.Header().Set("ETag", strOr(props, "etag", newETag()))
		w.Header().Set("Last-Modified", strOr(props, "lastModified", s.now(r.Context())))
		w.WriteHeader(http.StatusOK)
		return
	}
	prefix := r.URL.Query().Get("prefix")
	maxResults := 5000
	if v := r.URL.Query().Get("maxresults"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			maxResults = n
		}
	}
	st := s.store()
	q := `SELECT name, content_type, LENGTH(content), created_at, updated_at FROM azure_blobs WHERE workspace = ? AND container = ?`
	args := []any{workspacectx.From(r.Context()), name}
	if prefix != "" {
		q += ` AND name LIKE ? ESCAPE '\'`
		args = append(args, strings.ReplaceAll(prefix, "%", `\%`)+"%")
	}
	q += ` ORDER BY name LIMIT ?`
	args = append(args, maxResults)
	rows, err := st.DB().Query(st.Rebind(q), args...)
	if err != nil {
		writeStorageError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	defer rows.Close()
	enum := blobEnumerationXML{
		ServiceEndpoint: s.serviceEndpoint(r),
		ContainerName:   name,
		Prefix:          prefix,
		MaxResults:      maxResults,
		Blobs:           []blobItemXML{},
		NextMarker:      "",
	}
	for rows.Next() {
		var bName, ctype, created, updated string
		var size int64
		if err := rows.Scan(&bName, &ctype, &size, &created, &updated); err != nil {
			writeStorageError(w, http.StatusInternalServerError, "InternalError", err.Error())
			return
		}
		enum.Blobs = append(enum.Blobs, blobItemXML{
			Name: bName,
			Properties: blobPropsXML{
				LastModified:  updated,
				Etag:          newETag(),
				ContentLength: size,
				ContentType:   ctype,
				BlobType:      "BlockBlob",
				LeaseStatus:   "unlocked",
				LeaseState:    "available",
			},
		})
	}
	writeXML(w, http.StatusOK, enum)
}

func (s *blobService) headContainer(w http.ResponseWriter, r *http.Request, name string) {
	if _, err := s.containerRow(r, name); err != nil {
		setMSHeaders(w)
		w.WriteHeader(http.StatusNotFound)
		return
	}
	setMSHeaders(w)
	w.WriteHeader(http.StatusOK)
}

func (s *blobService) deleteContainer(w http.ResponseWriter, r *http.Request, name string) {
	st := s.store()
	workspace := workspacectx.From(r.Context())
	res, err := st.DB().Exec(st.Rebind(`DELETE FROM azure_blob_containers WHERE workspace = ? AND name = ?`), workspace, name)
	if err != nil {
		writeStorageError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeStorageError(w, http.StatusNotFound, "ContainerNotFound",
			"The specified container does not exist.")
		return
	}
	_, _ = st.DB().Exec(st.Rebind(`DELETE FROM azure_blobs WHERE workspace = ? AND container = ?`), workspace, name)
	_, _ = st.DB().Exec(st.Rebind(`DELETE FROM azure_blob_blocks WHERE workspace = ? AND container = ?`), workspace, name)
	if err := st.DeregisterResourceContext(r.Context(), "azure", "blob", "container", name); err != nil {
		s.log().Warn("azure: deregister container failed", "container", name, "err", err)
	}
	setMSHeaders(w)
	w.WriteHeader(http.StatusAccepted)
}

// blob dispatches /{container}/{blob...} operations.
func (s *blobService) blob(w http.ResponseWriter, r *http.Request) {
	container, name := r.PathValue("a"), r.PathValue("b")
	comp := r.URL.Query().Get("comp")
	switch r.Method {
	case http.MethodPut:
		switch comp {
		case "block":
			s.putBlock(w, r, container, name)
		case "blocklist":
			s.putBlockList(w, r, container, name)
		default:
			s.putBlob(w, r, container, name)
		}
	case http.MethodGet:
		if comp == "blocklist" {
			s.getBlockList(w, r, container, name)
			return
		}
		s.getBlob(w, r, container, name, comp == "metadata")
	case http.MethodHead:
		s.getBlob(w, r, container, name, true)
	case http.MethodDelete:
		s.deleteBlob(w, r, container, name)
	default:
		writeStorageError(w, http.StatusMethodNotAllowed, "UnsupportedHttpVerb",
			"The resource doesn't support specified Http Verb.")
	}
}

func (s *blobService) requireContainer(w http.ResponseWriter, r *http.Request, container string) bool {
	if _, err := s.containerRow(r, container); err != nil {
		writeStorageError(w, http.StatusNotFound, "ContainerNotFound",
			"The specified container does not exist.")
		return false
	}
	return true
}

func (s *blobService) putBlob(w http.ResponseWriter, r *http.Request, container, name string) {
	if !s.requireContainer(w, r, container) {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 256<<20))
	if err != nil {
		writeStorageError(w, http.StatusBadRequest, "InvalidBlobOrBlock", err.Error())
		return
	}
	ctype := r.Header.Get("Content-Type")
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	metadata := map[string]string{}
	for k := range r.Header {
		if strings.HasPrefix(strings.ToLower(k), "x-ms-meta-") {
			metadata[strings.ToLower(k)[len("x-ms-meta-"):]] = r.Header.Get(k)
		}
	}
	s.upsertBlob(w, r, container, name, body, ctype, mustJSON(metadata))
}

func (s *blobService) upsertBlob(w http.ResponseWriter, r *http.Request, container, name string, body []byte, ctype, metadataJSON string) {
	st := s.store()
	workspace := workspacectx.From(r.Context())
	now := s.now(r.Context())
	created := now
	if err := st.DB().QueryRow(st.Rebind(
		`SELECT created_at FROM azure_blobs WHERE workspace = ? AND container = ? AND name = ?`),
		workspace, container, name).Scan(&created); err != nil {
		created = now
	}
	if _, err := st.DB().Exec(st.Rebind(
		`INSERT INTO azure_blobs(workspace, container, name, content_type, content, metadata, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(workspace, container, name) DO UPDATE SET content_type=excluded.content_type,
			content=excluded.content, metadata=excluded.metadata, updated_at=excluded.updated_at`),
		workspace, container, name, ctype, body, metadataJSON, created, now); err != nil {
		writeStorageError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	// Any staged blocks are superseded by a direct put.
	_, _ = st.DB().Exec(st.Rebind(
		`DELETE FROM azure_blob_blocks WHERE workspace = ? AND container = ? AND blob = ?`), workspace, container, name)
	setMSHeaders(w)
	w.Header().Set("ETag", newETag())
	w.Header().Set("Last-Modified", now)
	w.Header().Set("x-ms-request-server-encrypted", "false")
	w.WriteHeader(http.StatusCreated)
}

func (s *blobService) putBlock(w http.ResponseWriter, r *http.Request, container, blob string) {
	if !s.requireContainer(w, r, container) {
		return
	}
	blockID := r.URL.Query().Get("blockid")
	if blockID == "" {
		writeStorageError(w, http.StatusBadRequest, "InvalidQueryParameterValue",
			"Value for one of the query parameters specified in the request URI is invalid: blockid required.")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 100<<20))
	if err != nil {
		writeStorageError(w, http.StatusBadRequest, "InvalidBlobOrBlock", err.Error())
		return
	}
	st := s.store()
	if _, err := st.DB().Exec(st.Rebind(
		`INSERT INTO azure_blob_blocks(workspace, container, blob, block_id, content, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(workspace, container, blob, block_id) DO UPDATE SET content=excluded.content,
			created_at=excluded.created_at`),
		workspacectx.From(r.Context()), container, blob, blockID, body, s.now(r.Context())); err != nil {
		writeStorageError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	setMSHeaders(w)
	w.WriteHeader(http.StatusCreated)
}

func (s *blobService) putBlockList(w http.ResponseWriter, r *http.Request, container, blob string) {
	if !s.requireContainer(w, r, container) {
		return
	}
	var list blockListCommitXML
	if err := xml.NewDecoder(r.Body).Decode(&list); err != nil {
		writeStorageError(w, http.StatusBadRequest, "InvalidXmlDocument",
			"The XML specified is not syntactically valid: "+err.Error())
		return
	}
	ids := append(append(append([]string{}, list.Latest...), list.Uncommitted...), list.Committed...)
	st := s.store()
	var assembled []byte
	for _, id := range ids {
		var chunk []byte
		if err := st.DB().QueryRow(st.Rebind(
			`SELECT content FROM azure_blob_blocks WHERE workspace = ? AND container = ? AND blob = ? AND block_id = ?`),
			workspacectx.From(r.Context()), container, blob, id).Scan(&chunk); err != nil {
			writeStorageError(w, http.StatusBadRequest, "InvalidBlockList",
				fmt.Sprintf("The specified block list is invalid: block %s not found.", id))
			return
		}
		assembled = append(assembled, chunk...)
	}
	ctype := r.Header.Get("x-ms-blob-content-type")
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	s.upsertBlob(w, r, container, blob, assembled, ctype, "{}")
}

func (s *blobService) getBlockList(w http.ResponseWriter, r *http.Request, container, blob string) {
	if !s.requireContainer(w, r, container) {
		return
	}
	st := s.store()
	var size int64
	err := st.DB().QueryRow(st.Rebind(
		`SELECT LENGTH(content) FROM azure_blobs WHERE workspace = ? AND container = ? AND name = ?`),
		workspacectx.From(r.Context()), container, blob).Scan(&size)
	if err != nil {
		writeStorageError(w, http.StatusNotFound, "BlobNotFound",
			"The specified blob does not exist.")
		return
	}
	out := blockListXML{
		CommittedBlocks:   []blockXML{},
		UncommittedBlocks: []blockXML{},
	}
	rows, err := st.DB().Query(st.Rebind(
		`SELECT block_id, LENGTH(content) FROM azure_blob_blocks WHERE workspace = ? AND container = ? AND blob = ? ORDER BY created_at`),
		workspacectx.From(r.Context()), container, blob)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var b blockXML
			if err := rows.Scan(&b.Name, &b.Size); err == nil {
				out.UncommittedBlocks = append(out.UncommittedBlocks, b)
			}
		}
	}
	writeXML(w, http.StatusOK, out)
}

func (s *blobService) getBlob(w http.ResponseWriter, r *http.Request, container, name string, headersOnly bool) {
	st := s.store()
	var content []byte
	var ctype, metadataJSON, updated string
	err := st.DB().QueryRow(st.Rebind(
		`SELECT content, content_type, metadata, updated_at FROM azure_blobs WHERE workspace = ? AND container = ? AND name = ?`),
		workspacectx.From(r.Context()), container, name).Scan(&content, &ctype, &metadataJSON, &updated)
	if err != nil {
		writeStorageError(w, http.StatusNotFound, "BlobNotFound",
			"The specified blob does not exist.")
		return
	}
	setMSHeaders(w)
	w.Header().Set("ETag", newETag())
	w.Header().Set("Last-Modified", updated)
	w.Header().Set("x-ms-blob-type", "BlockBlob")
	w.Header().Set("x-ms-lease-status", "unlocked")
	w.Header().Set("x-ms-lease-state", "available")
	var metadata map[string]string
	_ = json.Unmarshal([]byte(metadataJSON), &metadata)
	keys := make([]string, 0, len(metadata))
	for k := range metadata {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		w.Header().Set("x-ms-meta-"+k, metadata[k])
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	if headersOnly || r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(content)
}

func (s *blobService) deleteBlob(w http.ResponseWriter, r *http.Request, container, name string) {
	st := s.store()
	res, err := st.DB().Exec(st.Rebind(
		`DELETE FROM azure_blobs WHERE workspace = ? AND container = ? AND name = ?`),
		workspacectx.From(r.Context()), container, name)
	if err != nil {
		writeStorageError(w, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeStorageError(w, http.StatusNotFound, "BlobNotFound",
			"The specified blob does not exist.")
		return
	}
	_, _ = st.DB().Exec(st.Rebind(
		`DELETE FROM azure_blob_blocks WHERE workspace = ? AND container = ? AND blob = ?`),
		workspacectx.From(r.Context()), container, name)
	setMSHeaders(w)
	w.WriteHeader(http.StatusAccepted)
}
