package gcp

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// firestoreService implements SPEC §7 Firestore: REST v1 documents
// (createDocument, getDocument, listDocuments, patch, delete) and runQuery
// with equality filters, orderBy and limit. Documents are stored as JSON
// with a Firestore value-typed `fields` map ({"stringValue": ...} etc.).
type firestoreService struct {
	base
}

func newFirestoreService(b base) *firestoreService { return &firestoreService{base: b} }

func (s *firestoreService) Name() string { return "firestore" }
func (s *firestoreService) Migrations() []db.Migration {
	return firestoreMigrations(s.store())
}

func (s *firestoreService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/projects/{project}/databases/{db}/documents", s.createDocument)
	mux.HandleFunc("POST /v1/projects/{project}/databases/{db}/documents/{rest...}", s.postDocument)
	mux.HandleFunc("POST /v1/projects/{project}/databases/{db}/documents:runQuery", s.runQuery)
	mux.HandleFunc("GET /v1/projects/{project}/databases/{db}/documents", s.listDocuments)
	mux.HandleFunc("GET /v1/projects/{project}/databases/{db}/documents/{rest...}", s.getDocument)
	mux.HandleFunc("PATCH /v1/projects/{project}/databases/{db}/documents/{rest...}", s.patchDocument)
	mux.HandleFunc("DELETE /v1/projects/{project}/databases/{db}/documents/{rest...}", s.deleteDocument)
}

func docBase(project, dbname string) string {
	return fmt.Sprintf("projects/%s/databases/%s/documents", normalizeProject(project), dbname)
}

// docName joins a base path and a relative document path.
func docName(base, rel string) string {
	if rel == "" {
		return base
	}
	return base + "/" + strings.Trim(rel, "/")
}

// splitDocPath splits a relative document path into parent, collection and
// document id: "col/doc/sub/subdoc" -> ("col/doc", "sub", "subdoc").
func splitDocPath(rel string) (parent, collection, docID string) {
	parts := strings.Split(strings.Trim(rel, "/"), "/")
	if len(parts) < 2 {
		return "", "", ""
	}
	docID = parts[len(parts)-1]
	collection = parts[len(parts)-2]
	if len(parts) > 2 {
		parent = strings.Join(parts[:len(parts)-2], "/")
	}
	return parent, collection, docID
}

// fsDocID generates a Firestore-style 20-char document id.
func fsDocID() string {
	const alpha = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	raw := shortID() + shortID()[:4]
	out := make([]byte, 20)
	for i := range out {
		out[i] = alpha[int(raw[i])%len(alpha)]
	}
	return string(out)
}

type fsDoc struct {
	Name      string
	Fields    map[string]any
	CreateAt  string
	UpdateAt  string
	Parent    string
	CollectID string
	DocID     string
}

func (d *fsDoc) json() map[string]any {
	return map[string]any{
		"name":       d.Name,
		"fields":     d.Fields,
		"createTime": d.CreateAt,
		"updateTime": d.UpdateAt,
	}
}

func (s *firestoreService) scanDocs(ctx context.Context, where string, args ...any) ([]fsDoc, error) {
	q := `SELECT name, parent, collection, doc_id, fields, created_at, updated_at FROM gcp_firestore_documents WHERE workspace = ?`
	args = append([]any{workspacectx.From(ctx)}, args...)
	if where != "" {
		q += ` AND (` + where + `)`
	}
	q += ` ORDER BY name`
	rows, err := s.store().DB().Query(s.store().Rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []fsDoc
	for rows.Next() {
		var d fsDoc
		var fields string
		if err := rows.Scan(&d.Name, &d.Parent, &d.CollectID, &d.DocID, &fields, &d.CreateAt, &d.UpdateAt); err != nil {
			return nil, err
		}
		d.Fields = decodeAttrs(fields)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *firestoreService) getDoc(ctx context.Context, name string) (*fsDoc, error) {
	docs, err := s.scanDocs(ctx, `name = ?`, name)
	if err != nil || len(docs) == 0 {
		return nil, err
	}
	return &docs[0], nil
}

// putDoc upserts a document row and maintains the collection registry entry.
func (s *firestoreService) putDoc(ctx context.Context, project, dbname string, d *fsDoc) error {
	project = normalizeProject(project)
	attrs := d.json()
	if err := s.putPrimary(ctx, "gcp_firestore_documents", d.Name, "", mustJSON(attrs),
		[]string{"project", "database", "parent", "collection", "doc_id", "fields"},
		[]any{project, dbname, d.Parent, d.CollectID, d.DocID, mustJSON(d.Fields)}); err != nil {
		return err
	}
	s.registerCollection(ctx, project, dbname, d.Parent, d.CollectID)
	return nil
}

// registerCollection upserts the `collection` registry entry (SPEC §7
// resource type for firestore) with a live document count.
func (s *firestoreService) registerCollection(ctx context.Context, project, dbname, parent, collection string) {
	if collection == "" {
		return
	}
	regName := project + "/" + dbname + "/" + docName(parent, collection)
	var count int
	base := docBase(project, dbname)
	parentName := docName(base, parent)
	_ = s.store().DB().QueryRow(s.store().Rebind(
		`SELECT COUNT(1) FROM gcp_firestore_documents WHERE workspace = ? AND project = ? AND database = ? AND parent = ? AND collection = ?`),
		workspacectx.From(ctx), project, dbname, parent, collection).Scan(&count)
	attrs := map[string]any{
		"name":          collection,
		"path":          parentName + "/" + collection,
		"documentCount": count,
	}
	s.register(ctx, "firestore", "collection", regName, "", attrs)
}

// deregisterCollectionIfEmpty removes the collection registry entry when no
// documents remain.
func (s *firestoreService) deregisterCollectionIfEmpty(ctx context.Context, project, dbname, parent, collection string) {
	if collection == "" {
		return
	}
	var count int
	_ = s.store().DB().QueryRow(s.store().Rebind(
		`SELECT COUNT(1) FROM gcp_firestore_documents WHERE workspace = ? AND project = ? AND database = ? AND parent = ? AND collection = ?`),
		workspacectx.From(ctx), project, dbname, parent, collection).Scan(&count)
	regName := project + "/" + dbname + "/" + docName(parent, collection)
	if count == 0 {
		s.deregister(ctx, "firestore", "collection", regName)
		return
	}
	s.registerCollection(ctx, project, dbname, parent, collection)
}

// --- handlers ---

// postDocument dispatches POST .../documents/{rest...}: createDocument, or
// runQuery when the trailing segment carries a ":runQuery" suffix.
func (s *firestoreService) postDocument(w http.ResponseWriter, r *http.Request) {
	rest := r.PathValue("rest")
	if strings.HasSuffix(rest, ":runQuery") {
		s.runQuery(w, r)
		return
	}
	if i := strings.LastIndex(rest, ":"); i >= 0 && !strings.Contains(rest[i:], "/") {
		notFound(w, "unknown document action: "+rest)
		return
	}
	s.createDocument(w, r)
}

func (s *firestoreService) createDocument(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	dbname := r.PathValue("db")
	parentRel := r.PathValue("rest")
	body, err := readJSONBody(r)
	if err != nil {
		badRequest(w, "invalid JSON body: "+err.Error())
		return
	}
	collection := r.URL.Query().Get("collectionId")
	if collection == "" {
		// Allow parent path to carry the collection (lenient mode).
		parts := strings.Split(strings.Trim(parentRel, "/"), "/")
		if len(parts) >= 1 && parts[0] != "" {
			collection = parts[len(parts)-1]
			parentRel = strings.Join(parts[:len(parts)-1], "/")
		}
	}
	if collection == "" {
		badRequest(w, "collectionId query parameter is required")
		return
	}
	docID := r.URL.Query().Get("documentId")
	if docID == "" {
		docID = fsDocID()
	}
	base := docBase(project, dbname)
	rel := docName(parentRel, collection) + "/" + docID
	name := docName(base, rel)
	if existing, _ := s.getDoc(r.Context(), name); existing != nil {
		alreadyExists(w, fmt.Sprintf("document %s already exists", name))
		return
	}
	fields := obj(body, "fields")
	now := s.now(r.Context())
	d := &fsDoc{
		Name: name, Fields: fields, CreateAt: now, UpdateAt: now,
		Parent: parentRel, CollectID: collection, DocID: docID,
	}
	if err := s.putDoc(r.Context(), project, dbname, d); err != nil {
		internalErr(w, "create document: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, d.json())
}

// getDocument serves GET .../documents/{rest...}: an odd number of
// segments lists the collection (col or col/doc/subcol), an even number
// fetches one document (col/doc).
func (s *firestoreService) getDocument(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	dbname := r.PathValue("db")
	rest := strings.Trim(r.PathValue("rest"), "/")
	parts := strings.Split(rest, "/")
	if len(parts)%2 == 1 {
		s.listDocuments(w, r)
		return
	}
	name := docName(docBase(project, dbname), rest)
	d, err := s.getDoc(r.Context(), name)
	if err != nil {
		internalErr(w, "get document: "+err.Error())
		return
	}
	if d == nil {
		notFound(w, fmt.Sprintf("document %s not found", name))
		return
	}
	writeJSON(w, http.StatusOK, d.json())
}

func (s *firestoreService) listDocuments(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	dbname := r.PathValue("db")
	rest := strings.Trim(r.PathValue("rest"), "/")
	var docs []fsDoc
	var err error
	if rest == "" {
		docs, err = s.scanDocs(r.Context(), `project = ? AND database = ?`, project, dbname)
	} else {
		// rest is a collection path (even segments): parent + collection.
		parts := strings.Split(rest, "/")
		collection := parts[len(parts)-1]
		parent := strings.Join(parts[:len(parts)-1], "/")
		docs, err = s.scanDocs(r.Context(), `project = ? AND database = ? AND parent = ? AND collection = ?`,
			project, dbname, parent, collection)
	}
	if err != nil {
		internalErr(w, "list documents: "+err.Error())
		return
	}
	out := []any{}
	for _, d := range docs {
		out = append(out, d.json())
	}
	writeJSON(w, http.StatusOK, map[string]any{"documents": out})
}

// patchDocument upserts (merge) a document at the given path.
func (s *firestoreService) patchDocument(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	dbname := r.PathValue("db")
	rest := strings.Trim(r.PathValue("rest"), "/")
	body, err := readJSONBody(r)
	if err != nil {
		badRequest(w, "invalid JSON body: "+err.Error())
		return
	}
	name := docName(docBase(project, dbname), rest)
	parent, collection, docID := splitDocPath(rest)
	now := s.now(r.Context())
	d := &fsDoc{
		Name: name, CreateAt: now, UpdateAt: now,
		Parent: parent, CollectID: collection, DocID: docID,
		Fields: map[string]any{},
	}
	if existing, _ := s.getDoc(r.Context(), name); existing != nil {
		d.CreateAt = existing.CreateAt
		for k, v := range existing.Fields {
			d.Fields[k] = v
		}
	}
	for k, v := range obj(body, "fields") {
		d.Fields[k] = v
	}
	if err := s.putDoc(r.Context(), project, dbname, d); err != nil {
		internalErr(w, "patch document: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, d.json())
}

func (s *firestoreService) deleteDocument(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	dbname := r.PathValue("db")
	rest := strings.Trim(r.PathValue("rest"), "/")
	name := docName(docBase(project, dbname), rest)
	d, err := s.getDoc(r.Context(), name)
	if err != nil {
		internalErr(w, "delete document: "+err.Error())
		return
	}
	if d == nil {
		notFound(w, fmt.Sprintf("document %s not found", name))
		return
	}
	if err := s.deletePrimary(r.Context(), "gcp_firestore_documents", name); err != nil {
		internalErr(w, "delete document: "+err.Error())
		return
	}
	s.deregisterCollectionIfEmpty(r.Context(), project, dbname, d.Parent, d.CollectID)
	writeJSON(w, http.StatusOK, map[string]any{})
}

// --- runQuery ---

func (s *firestoreService) runQuery(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	dbname := r.PathValue("db")
	rest := strings.TrimSuffix(r.PathValue("rest"), ":runQuery")
	rest = strings.Trim(rest, "/")
	body, err := readJSONBody(r)
	if err != nil {
		badRequest(w, "invalid JSON body: "+err.Error())
		return
	}
	sq := obj(body, "structuredQuery")
	if len(sq) == 0 {
		badRequest(w, "structuredQuery is required")
		return
	}
	from, _ := sq["from"].([]any)
	if len(from) == 0 {
		badRequest(w, "structuredQuery.from is required")
		return
	}
	collection := str(objOf(from[0]), "collectionId")
	if collection == "" {
		badRequest(w, "structuredQuery.from[0].collectionId is required")
		return
	}
	// The query parent is the documents path in the URL (collection
	// ancestor); a root query has an empty parent.
	docs, err := s.scanDocs(r.Context(), `project = ? AND database = ? AND parent = ? AND collection = ?`,
		project, dbname, rest, collection)
	if err != nil {
		internalErr(w, "runQuery: "+err.Error())
		return
	}
	// where
	if where, ok := sq["where"].(map[string]any); ok {
		filters := flattenFilters(where)
		var kept []fsDoc
		for _, d := range docs {
			if matchAll(d.Fields, filters) {
				kept = append(kept, d)
			}
		}
		docs = kept
	}
	// orderBy
	type orderSpec struct {
		field string
		desc  bool
	}
	var orders []orderSpec
	if ob, ok := sq["orderBy"].([]any); ok {
		for _, o := range ob {
			om := objOf(o)
			orders = append(orders, orderSpec{
				field: str(obj(om, "field"), "fieldPath"),
				desc:  strings.HasPrefix(str(om, "direction"), "DESC"),
			})
		}
	}
	if len(orders) > 0 {
		sort.SliceStable(docs, func(i, j int) bool {
			for _, o := range orders {
				c := compareFSValues(docs[i].Fields[o.field], docs[j].Fields[o.field])
				if c != 0 {
					if o.desc {
						return c > 0
					}
					return c < 0
				}
			}
			return false
		})
	}
	// limit
	if lim, ok := sq["limit"].(float64); ok && int(lim) >= 0 && int(lim) < len(docs) {
		docs = docs[:int(lim)]
	}
	readTime := s.now(r.Context())
	out := []any{}
	for _, d := range docs {
		out = append(out, map[string]any{"document": d.json(), "readTime": readTime})
	}
	writeJSON(w, http.StatusOK, out)
}

func objOf(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// flattenFilters normalizes a `where` clause into a flat list of
// fieldFilters (compositeFilter AND semantics).
func flattenFilters(where map[string]any) []map[string]any {
	if cf := objOf(where["compositeFilter"]); len(cf) > 0 {
		var out []map[string]any
		if filters, ok := cf["filters"].([]any); ok {
			for _, f := range filters {
				out = append(out, flattenFilters(objOf(f))...)
			}
		}
		return out
	}
	if ff := objOf(where["fieldFilter"]); len(ff) > 0 {
		return []map[string]any{ff}
	}
	return nil
}

func matchAll(fields map[string]any, filters []map[string]any) bool {
	for _, f := range filters {
		path := str(obj(f, "field"), "fieldPath")
		op := strOr(f, "op", "EQUAL")
		if !matchFilter(compareFSValues(fields[path], f["value"]), op) {
			return false
		}
	}
	return true
}

// matchFilter interprets a comparison result under a filter operator.
func matchFilter(cmp int, op string) bool {
	switch op {
	case "EQUAL":
		return cmp == 0
	case "NOT_EQUAL":
		return cmp != 0
	case "LESS_THAN":
		return cmp < 0
	case "LESS_THAN_OR_EQUAL":
		return cmp <= 0
	case "GREATER_THAN":
		return cmp > 0
	case "GREATER_THAN_OR_EQUAL":
		return cmp >= 0
	default:
		// Unsupported operators (ARRAY_CONTAINS, IN, ...) match nothing
		// beyond equality fallback for emulator simplicity.
		return cmp == 0
	}
}

// fsValue unwraps a Firestore value-typed map into (typeRank, comparable).
// Type ranks follow Firestore's cross-type ordering: null < bool < number <
// string < timestamp.
func fsValue(v any) (int, float64, string) {
	m := objOf(v)
	if _, ok := m["nullValue"]; ok || len(m) == 0 {
		return 0, 0, ""
	}
	if b, ok := m["booleanValue"].(bool); ok {
		if b {
			return 1, 1, ""
		}
		return 1, 0, ""
	}
	if iv, ok := m["integerValue"]; ok {
		switch n := iv.(type) {
		case string:
			f, _ := strconv.ParseFloat(n, 64)
			return 2, f, ""
		case float64:
			return 2, n, ""
		}
	}
	if dv, ok := m["doubleValue"].(float64); ok {
		return 2, dv, ""
	}
	if sv, ok := m["stringValue"].(string); ok {
		return 3, 0, sv
	}
	if tv, ok := m["timestampValue"].(string); ok {
		return 4, 0, tv
	}
	return 5, 0, mustJSON(m)
}

// compareFSValues compares two Firestore value-typed values: -1/0/1.
func compareFSValues(a, b any) int {
	ra, fa, sa := fsValue(a)
	rb, fb, sb := fsValue(b)
	if ra != rb {
		if ra < rb {
			return -1
		}
		return 1
	}
	if fa != fb {
		if fa < fb {
			return -1
		}
		return 1
	}
	return strings.Compare(sa, sb)
}
