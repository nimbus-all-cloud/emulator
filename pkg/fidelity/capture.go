package fidelity

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/internalcall"
	"github.com/nimbus-all-cloud/emulator/pkg/sanitize"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

const maxCaptureInteractions = 500

const captureColumns = `c.id,c.workspace,c.name,c.description,c.status,c.source,c.provider,c.service,c.method,
	c.path_pattern,c.ignore_json_paths,c.unordered_json_paths,c.created_by,c.started_at,c.stopped_at,c.updated_at,
	(SELECT COUNT(*) FROM fidelity_interactions i WHERE i.workspace=c.workspace AND i.capture_id=c.id)`

func actor(ctx context.Context) string {
	if identity, ok := workspacectx.IdentityFrom(ctx); ok && identity.Principal != "" {
		return identity.Principal
	}
	return "anonymous"
}

func trim(value string, maximum int) string {
	value = strings.TrimSpace(value)
	if len(value) > maximum {
		return value[:maximum]
	}
	return value
}

func normalizePointers(values []string) ([]string, error) {
	if len(values) > 100 {
		return nil, fmt.Errorf("JSON pointer list exceeds 100 entries")
	}
	seen := map[string]bool{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || !strings.HasPrefix(value, "/") || len(value) > 512 {
			return nil, fmt.Errorf("JSON pointers must begin with / and be at most 512 bytes")
		}
		for index := 0; index < len(value); index++ {
			if value[index] == '~' && (index+1 >= len(value) || value[index+1] != '0' && value[index+1] != '1') {
				return nil, fmt.Errorf("invalid JSON pointer escape in %q", value)
			}
		}
		if !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	sort.Strings(result)
	return result, nil
}

func validateCaptureInput(input *CaptureInput) error {
	input.Name = trim(input.Name, 128)
	input.Description = trim(input.Description, 1024)
	input.Source = strings.ToLower(trim(input.Source, 16))
	input.Provider = strings.ToLower(trim(input.Provider, 16))
	input.Service = strings.ToLower(trim(input.Service, 64))
	input.Method = strings.ToUpper(trim(input.Method, 16))
	input.PathPattern = trim(input.PathPattern, 1024)
	if input.Name == "" {
		return fmt.Errorf("name is required")
	}
	if input.Source == "" {
		input.Source = "emulator"
	}
	if input.Source != "emulator" && input.Source != "external" && input.Source != "mixed" && input.Source != "import" {
		return fmt.Errorf("source must be emulator, external, mixed, or import")
	}
	if input.Provider != "" && input.Provider != "aws" && input.Provider != "azure" && input.Provider != "gcp" {
		return fmt.Errorf("provider must be aws, azure, gcp, or empty")
	}
	if strings.ContainsAny(input.Service, " /\\") {
		return fmt.Errorf("service must be a normalized service name")
	}
	if input.Method != "" {
		switch input.Method {
		case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			return fmt.Errorf("method is unsupported")
		}
	}
	if input.PathPattern != "" {
		if !strings.HasPrefix(input.PathPattern, "/") {
			return fmt.Errorf("path_pattern must begin with /")
		}
		if _, err := path.Match(input.PathPattern, input.PathPattern); err != nil {
			return fmt.Errorf("invalid path_pattern: %w", err)
		}
	}
	var err error
	if input.IgnoreJSONPaths, err = normalizePointers(input.IgnoreJSONPaths); err != nil {
		return err
	}
	if input.UnorderedJSONPaths, err = normalizePointers(input.UnorderedJSONPaths); err != nil {
		return err
	}
	return nil
}

func scanCapture(scanner interface{ Scan(...any) error }) (Capture, error) {
	var capture Capture
	var ignored, unordered string
	err := scanner.Scan(&capture.ID, &capture.Workspace, &capture.Name, &capture.Description, &capture.Status,
		&capture.Source, &capture.Provider, &capture.Service, &capture.Method, &capture.PathPattern,
		&ignored, &unordered, &capture.CreatedBy, &capture.StartedAt, &capture.StoppedAt,
		&capture.UpdatedAt, &capture.InteractionCount)
	if err == nil {
		_ = json.Unmarshal([]byte(ignored), &capture.IgnoreJSONPaths)
		_ = json.Unmarshal([]byte(unordered), &capture.UnorderedJSONPaths)
		if capture.IgnoreJSONPaths == nil {
			capture.IgnoreJSONPaths = []string{}
		}
		if capture.UnorderedJSONPaths == nil {
			capture.UnorderedJSONPaths = []string{}
		}
	}
	return capture, err
}

func (e *Engine) CreateCapture(ctx context.Context, input CaptureInput) (Capture, error) {
	if err := validateCaptureInput(&input); err != nil {
		return Capture{}, err
	}
	workspace := workspacectx.From(ctx)
	var active int
	if err := e.store.DB().QueryRowContext(ctx, e.store.Rebind(`SELECT COUNT(*) FROM fidelity_captures
		WHERE workspace=? AND status='recording'`), workspace).Scan(&active); err != nil {
		return Capture{}, err
	}
	if active >= 20 {
		return Capture{}, fmt.Errorf("workspace already has 20 active captures")
	}
	ignored, _ := json.Marshal(input.IgnoreJSONPaths)
	unordered, _ := json.Marshal(input.UnorderedJSONPaths)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	capture := Capture{
		ID: fidelityID("cap_"), Workspace: workspace, Name: input.Name, Description: input.Description,
		Status: "recording", Source: input.Source, Provider: input.Provider, Service: input.Service,
		Method: input.Method, PathPattern: input.PathPattern, IgnoreJSONPaths: input.IgnoreJSONPaths,
		UnorderedJSONPaths: input.UnorderedJSONPaths, CreatedBy: actor(ctx), StartedAt: now, UpdatedAt: now,
	}
	_, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`INSERT INTO fidelity_captures
		(workspace,id,name,description,status,source,provider,service,method,path_pattern,ignore_json_paths,
		unordered_json_paths,created_by,started_at,stopped_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`),
		capture.Workspace, capture.ID, capture.Name, capture.Description, capture.Status, capture.Source,
		capture.Provider, capture.Service, capture.Method, capture.PathPattern, string(ignored), string(unordered),
		capture.CreatedBy, capture.StartedAt, "", capture.UpdatedAt)
	if err != nil {
		return Capture{}, err
	}
	e.invalidate(workspace)
	return capture, nil
}

func (e *Engine) GetCapture(ctx context.Context, id string) (Capture, error) {
	return scanCapture(e.store.DB().QueryRowContext(ctx, e.store.Rebind(`SELECT `+captureColumns+`
		FROM fidelity_captures c WHERE c.workspace=? AND c.id=?`), workspacectx.From(ctx), id))
}

func (e *Engine) ListCaptures(ctx context.Context, limit int) ([]Capture, error) {
	if limit < 1 || limit > 500 {
		limit = 100
	}
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT `+captureColumns+`
		FROM fidelity_captures c WHERE c.workspace=? ORDER BY c.started_at DESC,c.id LIMIT ?`),
		workspacectx.From(ctx), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Capture{}
	for rows.Next() {
		capture, err := scanCapture(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, capture)
	}
	return result, rows.Err()
}

func (e *Engine) StopCapture(ctx context.Context, id string) (Capture, error) {
	workspace := workspacectx.From(ctx)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := e.store.DB().ExecContext(ctx, e.store.Rebind(`UPDATE fidelity_captures SET
		status='stopped',stopped_at=CASE WHEN stopped_at='' THEN ? ELSE stopped_at END,updated_at=?
		WHERE workspace=? AND id=?`), now, now, workspace, id)
	if err != nil {
		return Capture{}, err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		return Capture{}, sql.ErrNoRows
	}
	e.invalidate(workspace)
	return e.GetCapture(ctx, id)
}

func (e *Engine) DeleteCapture(ctx context.Context, id string) (bool, error) {
	workspace := workspacectx.From(ctx)
	tx, err := e.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, e.store.Rebind(`DELETE FROM fidelity_diffs WHERE workspace=? AND run_id IN
		(SELECT id FROM fidelity_replay_runs WHERE workspace=? AND capture_id=?)`), workspace, workspace, id); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, e.store.Rebind(`DELETE FROM fidelity_replay_runs WHERE workspace=? AND capture_id=?`), workspace, id); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, e.store.Rebind(`DELETE FROM fidelity_interactions WHERE workspace=? AND capture_id=?`), workspace, id); err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, e.store.Rebind(`DELETE FROM fidelity_captures WHERE workspace=? AND id=?`), workspace, id)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	changed, _ := result.RowsAffected()
	e.invalidate(workspace)
	return changed > 0, nil
}

func sanitizeImportedPayload(payload sanitize.Payload) (sanitize.Payload, error) {
	if err := sanitize.ValidatePayload(payload); err != nil {
		return sanitize.Payload{}, err
	}
	if payload.Omitted || payload.Text == "" {
		payload.Text = ""
		return payload, nil
	}
	safe := sanitize.PayloadBody([]byte(payload.Text), payload.ContentType)
	payload.Text = safe.Text
	if payload.SHA256 == "" {
		payload.SHA256 = safe.SHA256
	}
	if payload.Size == 0 {
		payload.Size = safe.Size
	}
	payload.Omitted = payload.Omitted || safe.Omitted
	payload.Truncated = payload.Truncated || safe.Truncated
	return payload, nil
}

func validateInteraction(interaction *Interaction) error {
	interaction.Source = strings.ToLower(trim(interaction.Source, 16))
	if interaction.Source == "" {
		interaction.Source = "external"
	}
	if interaction.Source != "external" && interaction.Source != "emulator" && interaction.Source != "import" {
		return fmt.Errorf("interaction source is invalid")
	}
	interaction.Provider = strings.ToLower(trim(interaction.Provider, 16))
	if interaction.Provider != "aws" && interaction.Provider != "azure" && interaction.Provider != "gcp" {
		return fmt.Errorf("provider must be aws, azure, or gcp")
	}
	interaction.Service = strings.ToLower(trim(interaction.Service, 64))
	interaction.Method = strings.ToUpper(trim(interaction.Method, 16))
	interaction.Path = trim(interaction.Path, 4096)
	if interaction.Service == "" || interaction.Method == "" || !strings.HasPrefix(interaction.Path, "/") || strings.ContainsAny(interaction.Path, "\r\n") {
		return fmt.Errorf("service, method, and absolute path are required")
	}
	if interaction.ResponseStatus < 100 || interaction.ResponseStatus > 599 {
		return fmt.Errorf("response_status must be between 100 and 599")
	}
	if interaction.DurationMS < 0 {
		return fmt.Errorf("duration_ms must be non-negative")
	}
	interaction.Query = sanitize.Query(interaction.Query)
	requestHeader := http.Header(interaction.RequestHeaders)
	responseHeader := http.Header(interaction.ResponseHeaders)
	interaction.RequestHeaders = sanitize.Headers(requestHeader)
	interaction.ResponseHeaders = sanitize.Headers(responseHeader)
	var err error
	if interaction.Request, err = sanitizeImportedPayload(interaction.Request); err != nil {
		return fmt.Errorf("request: %w", err)
	}
	if interaction.Response, err = sanitizeImportedPayload(interaction.Response); err != nil {
		return fmt.Errorf("response: %w", err)
	}
	if interaction.CapturedAt == "" {
		interaction.CapturedAt = time.Now().UTC().Format(time.RFC3339Nano)
	} else if _, err := time.Parse(time.RFC3339Nano, interaction.CapturedAt); err != nil {
		return fmt.Errorf("captured_at must be RFC3339")
	}
	return nil
}

func payloadValues(payload sanitize.Payload) []any {
	return []any{payload.Text, payload.SHA256, payload.Size, payload.ContentType, boolInt(payload.Truncated), boolInt(payload.Omitted)}
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func (e *Engine) AppendInteraction(ctx context.Context, captureID string, interaction Interaction) (Interaction, error) {
	if err := validateInteraction(&interaction); err != nil {
		return Interaction{}, err
	}
	workspace := workspacectx.From(ctx)
	tx, err := e.store.DB().BeginTx(ctx, nil)
	if err != nil {
		return Interaction{}, err
	}
	defer tx.Rollback()
	if e.store.Dialect() == "postgres" {
		if _, err := tx.ExecContext(ctx, e.store.Rebind(`SELECT pg_advisory_xact_lock(hashtext(?))`), "nimbus-capture:"+captureID); err != nil {
			return Interaction{}, err
		}
	}
	var status, captureSource, captureProvider, captureService, captureMethod, capturePath string
	if err := tx.QueryRowContext(ctx, e.store.Rebind(`SELECT status,source,provider,service,method,path_pattern
		FROM fidelity_captures WHERE workspace=? AND id=?`), workspace, captureID).Scan(&status, &captureSource,
		&captureProvider, &captureService, &captureMethod, &capturePath); err != nil {
		return Interaction{}, err
	}
	if status != "recording" {
		return Interaction{}, fmt.Errorf("capture is not recording")
	}
	if interaction.Source == "external" && captureSource != "external" && captureSource != "mixed" ||
		interaction.Source == "emulator" && captureSource != "emulator" && captureSource != "mixed" ||
		interaction.Source == "import" && captureSource != "import" {
		return Interaction{}, fmt.Errorf("interaction source does not match capture source")
	}
	if captureProvider != "" && captureProvider != interaction.Provider ||
		captureService != "" && captureService != interaction.Service ||
		captureMethod != "" && captureMethod != interaction.Method {
		return Interaction{}, fmt.Errorf("interaction does not match capture filters")
	}
	if capturePath != "" {
		matched, _ := path.Match(capturePath, interaction.Path)
		if !matched {
			return Interaction{}, fmt.Errorf("interaction does not match capture path filter")
		}
	}
	if err := tx.QueryRowContext(ctx, e.store.Rebind(`SELECT COALESCE(MAX(seq),0)+1 FROM fidelity_interactions
		WHERE workspace=? AND capture_id=?`), workspace, captureID).Scan(&interaction.Sequence); err != nil {
		return Interaction{}, err
	}
	if interaction.Sequence > maxCaptureInteractions {
		return Interaction{}, fmt.Errorf("capture interaction limit of %d reached", maxCaptureInteractions)
	}
	requestHeaders, _ := json.Marshal(interaction.RequestHeaders)
	responseHeaders, _ := json.Marshal(interaction.ResponseHeaders)
	requestValues := payloadValues(interaction.Request)
	responseValues := payloadValues(interaction.Response)
	query := `INSERT INTO fidelity_interactions
		(workspace,capture_id,seq,source,provider,service,method,path,query,request_headers,
		 request_body,request_sha256,request_size,request_content_type,request_truncated,request_omitted,
		 response_status,response_headers,response_body,response_sha256,response_size,response_content_type,
		 response_truncated,response_omitted,duration_ms,captured_at)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`
	args := []any{workspace, captureID, interaction.Sequence, interaction.Source, interaction.Provider,
		interaction.Service, interaction.Method, interaction.Path, interaction.Query, string(requestHeaders)}
	args = append(args, requestValues...)
	args = append(args, interaction.ResponseStatus, string(responseHeaders))
	args = append(args, responseValues...)
	args = append(args, interaction.DurationMS, interaction.CapturedAt)
	if err := tx.QueryRowContext(ctx, e.store.Rebind(query), args...).Scan(&interaction.ID); err != nil {
		return Interaction{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, e.store.Rebind(`UPDATE fidelity_captures SET updated_at=? WHERE workspace=? AND id=?`), now, workspace, captureID); err != nil {
		return Interaction{}, err
	}
	if err := tx.Commit(); err != nil {
		return Interaction{}, err
	}
	interaction.Workspace, interaction.CaptureID = workspace, captureID
	return interaction, nil
}

func scanInteraction(scanner interface{ Scan(...any) error }) (Interaction, error) {
	var interaction Interaction
	var requestHeaders, responseHeaders string
	var requestTruncated, requestOmitted, responseTruncated, responseOmitted int
	err := scanner.Scan(&interaction.ID, &interaction.Workspace, &interaction.CaptureID, &interaction.Sequence,
		&interaction.Source, &interaction.Provider, &interaction.Service, &interaction.Method, &interaction.Path,
		&interaction.Query, &requestHeaders, &interaction.Request.Text, &interaction.Request.SHA256,
		&interaction.Request.Size, &interaction.Request.ContentType, &requestTruncated, &requestOmitted,
		&interaction.ResponseStatus, &responseHeaders, &interaction.Response.Text, &interaction.Response.SHA256,
		&interaction.Response.Size, &interaction.Response.ContentType, &responseTruncated, &responseOmitted,
		&interaction.DurationMS, &interaction.CapturedAt)
	if err == nil {
		_ = json.Unmarshal([]byte(requestHeaders), &interaction.RequestHeaders)
		_ = json.Unmarshal([]byte(responseHeaders), &interaction.ResponseHeaders)
		interaction.Request.Truncated, interaction.Request.Omitted = requestTruncated != 0, requestOmitted != 0
		interaction.Response.Truncated, interaction.Response.Omitted = responseTruncated != 0, responseOmitted != 0
		if interaction.RequestHeaders == nil {
			interaction.RequestHeaders = map[string][]string{}
		}
		if interaction.ResponseHeaders == nil {
			interaction.ResponseHeaders = map[string][]string{}
		}
	}
	return interaction, err
}

const interactionColumns = `id,workspace,capture_id,seq,source,provider,service,method,path,query,request_headers,
	request_body,request_sha256,request_size,request_content_type,request_truncated,request_omitted,response_status,
	response_headers,response_body,response_sha256,response_size,response_content_type,response_truncated,response_omitted,
	duration_ms,captured_at`

func (e *Engine) ListInteractions(ctx context.Context, captureID string) ([]Interaction, error) {
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT `+interactionColumns+`
		FROM fidelity_interactions WHERE workspace=? AND capture_id=? ORDER BY seq`), workspacectx.From(ctx), captureID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Interaction{}
	for rows.Next() {
		interaction, err := scanInteraction(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, interaction)
	}
	return result, rows.Err()
}

func (e *Engine) ExportCassette(ctx context.Context, id string) (Cassette, error) {
	capture, err := e.GetCapture(ctx, id)
	if err != nil {
		return Cassette{}, err
	}
	interactions, err := e.ListInteractions(ctx, id)
	if err != nil {
		return Cassette{}, err
	}
	capture.Workspace, capture.ID, capture.CreatedBy = "", "", ""
	for index := range interactions {
		interactions[index].ID = 0
		interactions[index].Workspace = ""
		interactions[index].CaptureID = ""
	}
	return Cassette{Format: "nimbus-cassette-v1", ExportedAt: time.Now().UTC().Format(time.RFC3339Nano), Capture: capture, Interactions: interactions}, nil
}

func (e *Engine) ImportCassette(ctx context.Context, cassette Cassette) (Capture, error) {
	if cassette.Format != "nimbus-cassette-v1" {
		return Capture{}, fmt.Errorf("format must be nimbus-cassette-v1")
	}
	if len(cassette.Interactions) > maxCaptureInteractions {
		return Capture{}, fmt.Errorf("cassette exceeds %d interactions", maxCaptureInteractions)
	}
	input := CaptureInput{
		Name: cassette.Capture.Name, Description: cassette.Capture.Description, Source: "import",
		Provider: cassette.Capture.Provider, Service: cassette.Capture.Service, Method: cassette.Capture.Method,
		PathPattern: cassette.Capture.PathPattern, IgnoreJSONPaths: cassette.Capture.IgnoreJSONPaths,
		UnorderedJSONPaths: cassette.Capture.UnorderedJSONPaths,
	}
	capture, err := e.CreateCapture(ctx, input)
	if err != nil {
		return Capture{}, err
	}
	for _, interaction := range cassette.Interactions {
		interaction.Source = "import"
		if _, err := e.AppendInteraction(ctx, capture.ID, interaction); err != nil {
			_, _ = e.DeleteCapture(ctx, capture.ID)
			return Capture{}, fmt.Errorf("import interaction %d: %w", interaction.Sequence, err)
		}
	}
	return e.StopCapture(ctx, capture.ID)
}

func (e *Engine) activeCaptures(ctx context.Context) ([]Capture, error) {
	workspace := workspacectx.From(ctx)
	e.cacheMu.RLock()
	cached, ok := e.cache[workspace]
	e.cacheMu.RUnlock()
	if ok && time.Since(cached.loadedAt) < time.Second {
		return cached.items, nil
	}
	rows, err := e.store.DB().QueryContext(ctx, e.store.Rebind(`SELECT `+captureColumns+`
		FROM fidelity_captures c WHERE c.workspace=? AND c.status='recording' AND c.source IN ('emulator','mixed')
		ORDER BY c.started_at,c.id`), workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Capture{}
	for rows.Next() {
		capture, err := scanCapture(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, capture)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	e.cacheMu.Lock()
	e.cache[workspace] = captureCache{loadedAt: time.Now(), items: items}
	e.cacheMu.Unlock()
	return items, nil
}

func captureMatches(capture Capture, provider, service string, request *http.Request) bool {
	if capture.Provider != "" && capture.Provider != provider || capture.Service != "" && capture.Service != service {
		return false
	}
	if capture.Method != "" && capture.Method != request.Method {
		return false
	}
	if capture.PathPattern != "" {
		matched, _ := path.Match(capture.PathPattern, request.URL.Path)
		return matched
	}
	return true
}

type captureWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	total       int64
	hash        hash.Hash
	prefix      bytes.Buffer
}

func newCaptureWriter(writer http.ResponseWriter) *captureWriter {
	return &captureWriter{ResponseWriter: writer, status: http.StatusOK, hash: sha256.New()}
}

func (writer *captureWriter) WriteHeader(status int) {
	if writer.wroteHeader {
		return
	}
	writer.wroteHeader = true
	writer.status = status
	writer.ResponseWriter.WriteHeader(status)
}

func (writer *captureWriter) Write(body []byte) (int, error) {
	if !writer.wroteHeader {
		writer.wroteHeader = true
		writer.status = http.StatusOK
	}
	_, _ = writer.hash.Write(body)
	writer.total += int64(len(body))
	remaining := sanitize.MaxPayloadBytes + 1 - writer.prefix.Len()
	if remaining > 0 {
		if len(body) > remaining {
			_, _ = writer.prefix.Write(body[:remaining])
		} else {
			_, _ = writer.prefix.Write(body)
		}
	}
	return writer.ResponseWriter.Write(body)
}

func (writer *captureWriter) Flush() {
	if flusher, ok := writer.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (writer *captureWriter) payload(contentType string) sanitize.Payload {
	digest := hex.EncodeToString(writer.hash.Sum(nil))
	return sanitize.PayloadPrefix(writer.prefix.Bytes(), writer.total, digest, contentType)
}

// Interceptor records sanitized emulator traffic into every matching active
// capture. It runs inside workspace auth and never blocks a provider response
// when capture persistence fails.
func (e *Engine) Interceptor() func(string, string, http.Handler) http.Handler {
	return func(provider, service string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			// Only an in-process marker can suppress recursive replay capture. An
			// HTTP header would let an external caller silently evade recording.
			if internalcall.Trusted(request.Context()) {
				next.ServeHTTP(response, request)
				return
			}
			captures, err := e.activeCaptures(request.Context())
			if err != nil {
				e.logger.Warn("fidelity: load active captures", "err", err)
				next.ServeHTTP(response, request)
				return
			}
			matched := []Capture{}
			for _, capture := range captures {
				if captureMatches(capture, provider, service, request) {
					matched = append(matched, capture)
				}
			}
			if len(matched) == 0 {
				next.ServeHTTP(response, request)
				return
			}
			started := time.Now()
			var requestBody []byte
			if request.Body != nil {
				requestBody, err = io.ReadAll(request.Body)
				_ = request.Body.Close()
				if err != nil {
					requestBody = nil
				}
				request.Body = io.NopCloser(bytes.NewReader(requestBody))
				request.ContentLength = int64(len(requestBody))
			}
			writer := newCaptureWriter(response)
			next.ServeHTTP(writer, request)
			interaction := Interaction{
				Source: "emulator", Provider: provider, Service: service, Method: request.Method,
				Path: request.URL.Path, Query: sanitize.Query(request.URL.RawQuery),
				RequestHeaders: sanitize.Headers(request.Header),
				Request:        sanitize.PayloadBody(requestBody, request.Header.Get("Content-Type")),
				ResponseStatus: writer.status, ResponseHeaders: sanitize.Headers(writer.Header()),
				Response:   writer.payload(writer.Header().Get("Content-Type")),
				DurationMS: time.Since(started).Milliseconds(), CapturedAt: time.Now().UTC().Format(time.RFC3339Nano),
			}
			for _, capture := range matched {
				if _, err := e.AppendInteraction(request.Context(), capture.ID, interaction); err != nil {
					e.logger.Warn("fidelity: append capture interaction", "capture", capture.ID, "err", err)
				}
			}
		})
	}
}
