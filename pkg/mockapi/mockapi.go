package mockapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const maxDocumentBytes = 4 << 20

var specNamePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

type Manager struct {
	store *db.Store
}

func New(store *db.Store) (*Manager, error) {
	if store == nil {
		return nil, errors.New("mock API store is required")
	}
	return &Manager{store: store}, nil
}

// RegisterRoutes mounts management and runtime routes.
func RegisterRoutes(mux *http.ServeMux, manager *Manager) {
	mux.HandleFunc("GET /api/v1/mocks", manager.handleList)
	mux.HandleFunc("POST /api/v1/mocks", manager.handleCreate)
	mux.HandleFunc("GET /api/v1/mocks/{name}", manager.handleGet)
	mux.HandleFunc("PUT /api/v1/mocks/{name}", manager.handlePut)
	mux.HandleFunc("DELETE /api/v1/mocks/{name}", manager.handleDelete)
	mux.HandleFunc("/mock/{name}", manager.handleRuntime)
	mux.HandleFunc("/mock/{name}/{path...}", manager.handleRuntime)
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func validateInput(input *SpecInput) (string, []operation, []byte, error) {
	input.Name = strings.ToLower(strings.TrimSpace(input.Name))
	input.Description = strings.TrimSpace(input.Description)
	if !specNamePattern.MatchString(input.Name) {
		return "", nil, nil, errors.New("name must be a lowercase DNS label")
	}
	if len(input.Description) > 1024 {
		return "", nil, nil, errors.New("description must not exceed 1024 bytes")
	}
	if len(input.Document) == 0 || len(input.Document) > maxDocumentBytes {
		return "", nil, nil, errors.New("document is required and must not exceed 4 MiB")
	}
	return compileDocument(input.Document)
}

func (m *Manager) Create(ctx context.Context, input SpecInput) (Spec, error) {
	version, operations, document, err := validateInput(&input)
	if err != nil {
		return Spec{}, err
	}
	encoded, _ := json.Marshal(operations)
	stamp := now()
	spec := Spec{
		Name: input.Name, Workspace: workspacectx.From(ctx), Description: input.Description,
		OpenAPIVersion: version, OperationCount: len(operations),
		CreatedAt: stamp, UpdatedAt: stamp, Document: document,
	}
	_, err = m.store.DB().ExecContext(ctx, m.store.Rebind(`INSERT INTO ext_mock_specs
		(workspace,name,description,openapi_version,document,operations,operation_count,created_at,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)`), spec.Workspace, spec.Name, spec.Description,
		spec.OpenAPIVersion, string(document), string(encoded), spec.OperationCount,
		spec.CreatedAt, spec.UpdatedAt)
	return spec, err
}

func scanSpec(scanner interface{ Scan(...any) error }) (Spec, []operation, error) {
	var spec Spec
	var document, encoded string
	err := scanner.Scan(&spec.Name, &spec.Workspace, &spec.Description,
		&spec.OpenAPIVersion, &document, &encoded, &spec.OperationCount,
		&spec.CreatedAt, &spec.UpdatedAt)
	operations := []operation{}
	if err == nil {
		spec.Document = json.RawMessage(document)
		if unmarshalErr := json.Unmarshal([]byte(encoded), &operations); unmarshalErr != nil {
			return Spec{}, nil, unmarshalErr
		}
	}
	return spec, operations, err
}

func (m *Manager) Get(ctx context.Context, name string) (Spec, []operation, error) {
	return scanSpec(m.store.DB().QueryRowContext(ctx, m.store.Rebind(`SELECT
		name,workspace,description,openapi_version,document,operations,operation_count,created_at,updated_at
		FROM ext_mock_specs WHERE workspace=? AND name=?`), workspacectx.From(ctx), name))
}

func (m *Manager) List(ctx context.Context) ([]Spec, error) {
	rows, err := m.store.DB().QueryContext(ctx, m.store.Rebind(`SELECT
		name,workspace,description,openapi_version,document,operations,operation_count,created_at,updated_at
		FROM ext_mock_specs WHERE workspace=? ORDER BY name`), workspacectx.From(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	output := []Spec{}
	for rows.Next() {
		spec, _, err := scanSpec(rows)
		if err != nil {
			return nil, err
		}
		spec.Document = nil
		output = append(output, spec)
	}
	return output, rows.Err()
}

func (m *Manager) Put(ctx context.Context, name string, input SpecInput) (Spec, error) {
	input.Name = name
	current, _, err := m.Get(ctx, name)
	if err != nil {
		return Spec{}, err
	}
	version, operations, document, err := validateInput(&input)
	if err != nil {
		return Spec{}, err
	}
	encoded, _ := json.Marshal(operations)
	current.Description, current.OpenAPIVersion = input.Description, version
	current.Document, current.OperationCount, current.UpdatedAt = document, len(operations), now()
	_, err = m.store.DB().ExecContext(ctx, m.store.Rebind(`UPDATE ext_mock_specs SET
		description=?,openapi_version=?,document=?,operations=?,operation_count=?,updated_at=?
		WHERE workspace=? AND name=?`), current.Description, current.OpenAPIVersion,
		string(document), string(encoded), current.OperationCount, current.UpdatedAt,
		current.Workspace, current.Name)
	return current, err
}

func (m *Manager) Delete(ctx context.Context, name string) (bool, error) {
	result, err := m.store.DB().ExecContext(ctx, m.store.Rebind(
		`DELETE FROM ext_mock_specs WHERE workspace=? AND name=?`),
		workspacectx.From(ctx), name)
	if err != nil {
		return false, err
	}
	changed, _ := result.RowsAffected()
	return changed > 0, nil
}

func requireManager(w http.ResponseWriter, request *http.Request) bool {
	identity, ok := workspacectx.IdentityFrom(request.Context())
	if !ok || identity.Principal == "" || identity.Role == "admin" {
		return true
	}
	writeError(w, http.StatusForbidden, "workspace administrator role required")
	return false
}

func decodeInput(w http.ResponseWriter, request *http.Request) (SpecInput, error) {
	defer request.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, request.Body, maxDocumentBytes+(64<<10)))
	decoder.DisallowUnknownFields()
	var input SpecInput
	if err := decoder.Decode(&input); err != nil {
		return SpecInput{}, err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return SpecInput{}, errors.New("expected one JSON object")
		}
		return SpecInput{}, err
	}
	return input, nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func (m *Manager) handleList(w http.ResponseWriter, request *http.Request) {
	items, err := m.List(request.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list mock specs failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mocks": items})
}

func (m *Manager) handleCreate(w http.ResponseWriter, request *http.Request) {
	if !requireManager(w, request) {
		return
	}
	input, err := decodeInput(w, request)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if _, _, err := m.Get(request.Context(), strings.ToLower(strings.TrimSpace(input.Name))); err == nil {
		writeError(w, http.StatusConflict, "mock spec already exists")
		return
	} else if !errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusInternalServerError, "mock lookup failed")
		return
	}
	spec, err := m.Create(request.Context(), input)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, spec)
}

func (m *Manager) handleGet(w http.ResponseWriter, request *http.Request) {
	spec, _, err := m.Get(request.Context(), request.PathValue("name"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "mock spec not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "get mock spec failed")
		return
	}
	writeJSON(w, http.StatusOK, spec)
}

func (m *Manager) handlePut(w http.ResponseWriter, request *http.Request) {
	if !requireManager(w, request) {
		return
	}
	input, err := decodeInput(w, request)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	spec, err := m.Put(request.Context(), request.PathValue("name"), input)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "mock spec not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, spec)
}

func (m *Manager) handleDelete(w http.ResponseWriter, request *http.Request) {
	if !requireManager(w, request) {
		return
	}
	deleted, err := m.Delete(request.Context(), request.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "delete mock spec failed")
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, "mock spec not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *Manager) handleRuntime(w http.ResponseWriter, request *http.Request) {
	_, operations, err := m.Get(request.Context(), request.PathValue("name"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "mock spec not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "load mock spec failed")
		return
	}
	path := "/"
	if value := request.PathValue("path"); value != "" {
		path = "/" + value
	}
	allowed := map[string]bool{}
	var selected *operation
	for index := range operations {
		candidate := &operations[index]
		if !pathMatches(candidate.Path, path) {
			continue
		}
		allowed[candidate.Method] = true
		method := request.Method
		if method == http.MethodHead && candidate.Method == http.MethodGet {
			method = http.MethodGet
		}
		if candidate.Method == method && (selected == nil || literalSegments(candidate.Path) > literalSegments(selected.Path)) {
			selected = candidate
		}
	}
	if selected == nil {
		if len(allowed) == 0 {
			writeError(w, http.StatusNotFound, "mock operation not found")
			return
		}
		methods := make([]string, 0, len(allowed))
		for method := range allowed {
			methods = append(methods, method)
		}
		sort.Strings(methods)
		w.Header().Set("Allow", strings.Join(methods, ", "))
		writeError(w, http.StatusMethodNotAllowed, "mock method not allowed")
		return
	}
	for name, value := range selected.Headers {
		w.Header().Set(name, value)
	}
	if selected.ContentType != "" {
		w.Header().Set("Content-Type", selected.ContentType)
	}
	w.Header().Set("X-Nimbus-Mock", request.PathValue("name"))
	w.WriteHeader(selected.Status)
	if request.Method != http.MethodHead && len(selected.Body) > 0 {
		_, _ = w.Write(selected.Body)
	}
}

func pathMatches(template, actual string) bool {
	left := strings.Split(strings.Trim(template, "/"), "/")
	right := strings.Split(strings.Trim(actual, "/"), "/")
	if template == "/" {
		left = nil
	}
	if actual == "/" {
		right = nil
	}
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if strings.HasPrefix(left[index], "{") && strings.HasSuffix(left[index], "}") {
			if right[index] == "" {
				return false
			}
			continue
		}
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func literalSegments(path string) int {
	count := 0
	for _, segment := range strings.Split(strings.Trim(path, "/"), "/") {
		if segment != "" && !strings.HasPrefix(segment, "{") {
			count++
		}
	}
	return count
}

func (m *Manager) String() string {
	return fmt.Sprintf("mockapi.Manager(%p)", m.store)
}
