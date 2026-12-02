package gcp

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

// secretManagerService implements SPEC §7 Secret Manager:
// v1/projects/{p}/secrets CRUD, addVersion and versions/{v}:access
// (including the "latest" alias).
type secretManagerService struct {
	base
}

func newSecretManagerService(b base) *secretManagerService {
	return &secretManagerService{base: b}
}

func (s *secretManagerService) Name() string { return "secretmanager" }
func (s *secretManagerService) Migrations() []db.Migration {
	return secretManagerMigrations(s.store())
}

func (s *secretManagerService) RegisterHTTP(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/projects/{project}/secrets", s.createSecret)
	mux.HandleFunc("GET /v1/projects/{project}/secrets", s.listSecrets)
	// {rest...} carries {secret}, {secret}/versions[/{v}[:access]] and
	// action suffixes ({secret}:addVersion) which Go mux wildcards cannot
	// express — parsed manually.
	mux.HandleFunc("GET /v1/projects/{project}/secrets/{rest...}", s.getSecret)
	mux.HandleFunc("DELETE /v1/projects/{project}/secrets/{rest...}", s.deleteSecret)
	mux.HandleFunc("POST /v1/projects/{project}/secrets/{rest...}", s.secretAction)
}

func secretName(project, id string) string {
	return fmt.Sprintf("projects/%s/secrets/%s", normalizeProject(project), id)
}

// secretJSON renders a Secret resource from a primary row (addendum A
// overlay for externally imported minimal rows).
func secretJSON(row *primaryRow) map[string]any {
	attrs := decodeAttrs(row.Attributes)
	out := map[string]any{}
	for k, v := range attrs {
		out[k] = v
	}
	out["name"] = row.Name
	if _, ok := out["createTime"]; !ok {
		out["createTime"] = row.CreatedAt
	}
	if _, ok := out["replication"]; !ok {
		out["replication"] = map[string]any{"automatic": map[string]any{}}
	}
	if _, ok := out["labels"]; !ok {
		out["labels"] = map[string]any{}
	}
	return out
}

func (s *secretManagerService) createSecret(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	id := r.URL.Query().Get("secretId")
	if id == "" {
		// Lenient: accept the id in the body name or a generated one.
		body, _ := readJSONBody(r)
		id = str(body, "secretId")
		if id == "" {
			_, last := splitResourceName(str(body, "name"))
			id = last
		}
		if id == "" {
			badRequest(w, "secretId query parameter is required")
			return
		}
		s.createSecretWithID(r.Context(), w, project, id, body)
		return
	}
	body, err := readJSONBody(r)
	if err != nil {
		badRequest(w, "invalid JSON body: "+err.Error())
		return
	}
	s.createSecretWithID(r.Context(), w, project, id, body)
}

func (s *secretManagerService) createSecretWithID(ctx context.Context, w http.ResponseWriter, project, id string, body map[string]any) {
	name := secretName(project, id)
	if existing, _ := s.getPrimary(ctx, "gcp_secrets", name); existing != nil {
		alreadyExists(w, fmt.Sprintf("secret %s already exists", name))
		return
	}
	attrs := map[string]any{}
	for k, v := range body {
		attrs[k] = v
	}
	attrs["name"] = name
	attrs["createTime"] = s.now(ctx)
	if _, ok := attrs["replication"]; !ok {
		attrs["replication"] = map[string]any{"automatic": map[string]any{}}
	}
	if err := s.putPrimary(ctx, "gcp_secrets", name, "", mustJSON(attrs), nil, nil); err != nil {
		internalErr(w, "create secret: "+err.Error())
		return
	}
	s.register(ctx, "secretmanager", "secret", name, "", attrs)
	writeJSON(w, http.StatusOK, secretJSON(&primaryRow{Name: name, Attributes: mustJSON(attrs), CreatedAt: s.now(ctx), UpdatedAt: s.now(ctx)}))
}

func (s *secretManagerService) listSecrets(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	rows, err := s.listPrimary(r.Context(), "gcp_secrets", "")
	if err != nil {
		internalErr(w, "list secrets: "+err.Error())
		return
	}
	prefix := "projects/" + project + "/"
	out := []any{}
	for i := range rows {
		if !strings.HasPrefix(rows[i].Name, prefix) {
			continue
		}
		out = append(out, secretJSON(&rows[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"secrets": out, "totalSize": len(out)})
}

// getSecret handles GET .../secrets/{secret}, .../{secret}/versions,
// .../{secret}/versions/{v} and .../{secret}/versions/{v}:access.
func (s *secretManagerService) getSecret(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	rest := strings.Trim(r.PathValue("rest"), "/")
	parts := strings.Split(rest, "/")
	name := secretName(project, parts[0])

	switch {
	case len(parts) == 1:
		row, err := s.getPrimary(r.Context(), "gcp_secrets", name)
		if err != nil {
			internalErr(w, "get secret: "+err.Error())
			return
		}
		if row == nil {
			notFound(w, fmt.Sprintf("secret %s not found", name))
			return
		}
		writeJSON(w, http.StatusOK, secretJSON(row))
	case len(parts) == 2 && parts[1] == "versions":
		s.listVersions(r.Context(), w, name)
	case len(parts) == 3 && parts[1] == "versions":
		version := parts[2]
		if strings.HasSuffix(version, ":access") {
			s.accessVersion(r.Context(), w, name, strings.TrimSuffix(version, ":access"))
			return
		}
		s.getVersion(r.Context(), w, name, version)
	default:
		notFound(w, "unknown secret path: "+rest)
	}
}

func (s *secretManagerService) listVersions(ctx context.Context, w http.ResponseWriter, secret string) {
	if row, _ := s.getPrimary(ctx, "gcp_secrets", secret); row == nil {
		notFound(w, fmt.Sprintf("secret %s not found", secret))
		return
	}
	versions, err := s.versionRows(ctx, secret)
	if err != nil {
		internalErr(w, "list versions: "+err.Error())
		return
	}
	out := []any{}
	for _, v := range versions {
		out = append(out, versionJSON(secret, v))
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": out, "totalSize": len(out)})
}

type versionRow struct {
	Version   string
	Data      []byte
	State     string
	CreatedAt string
}

func (s *secretManagerService) versionRows(ctx context.Context, secret string) ([]versionRow, error) {
	rows, err := s.store().DB().Query(s.store().Rebind(
		`SELECT version, data, state, created_at FROM gcp_secret_versions
		 WHERE workspace = ? AND secret = ? ORDER BY LENGTH(version), version`), workspacectx.From(ctx), secret)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []versionRow
	for rows.Next() {
		var v versionRow
		if err := rows.Scan(&v.Version, &v.Data, &v.State, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func versionJSON(secret string, v versionRow) map[string]any {
	return map[string]any{
		"name":       secret + "/versions/" + v.Version,
		"state":      v.State,
		"createTime": v.CreatedAt,
	}
}

// resolveVersion maps "latest" (or empty) to the highest enabled version.
func (s *secretManagerService) resolveVersion(ctx context.Context, secret, version string) (*versionRow, error) {
	if version == "" || version == "latest" {
		versions, err := s.versionRows(ctx, secret)
		if err != nil || len(versions) == 0 {
			return nil, err
		}
		for i := len(versions) - 1; i >= 0; i-- {
			if versions[i].State == "ENABLED" {
				return &versions[i], nil
			}
		}
		return nil, nil
	}
	row := s.store().DB().QueryRow(s.store().Rebind(
		`SELECT version, data, state, created_at FROM gcp_secret_versions
		 WHERE workspace = ? AND secret = ? AND version = ?`), workspacectx.From(ctx), secret, version)
	var v versionRow
	if err := row.Scan(&v.Version, &v.Data, &v.State, &v.CreatedAt); err != nil {
		return nil, err
	}
	return &v, nil
}

func (s *secretManagerService) getVersion(ctx context.Context, w http.ResponseWriter, secret, version string) {
	v, err := s.resolveVersion(ctx, secret, version)
	if err != nil && err != sql.ErrNoRows {
		internalErr(w, "get version: "+err.Error())
		return
	}
	if v == nil || err == sql.ErrNoRows {
		notFound(w, fmt.Sprintf("version %s of %s not found", version, secret))
		return
	}
	writeJSON(w, http.StatusOK, versionJSON(secret, *v))
}

// accessVersion serves .../versions/{v}:access (SPEC §7).
func (s *secretManagerService) accessVersion(ctx context.Context, w http.ResponseWriter, secret, version string) {
	v, err := s.resolveVersion(ctx, secret, version)
	if err != nil && err != sql.ErrNoRows {
		internalErr(w, "access version: "+err.Error())
		return
	}
	if v == nil || err == sql.ErrNoRows {
		notFound(w, fmt.Sprintf("version %s of %s not found", version, secret))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name": secret + "/versions/" + v.Version,
		"payload": map[string]any{
			"data": base64.StdEncoding.EncodeToString(v.Data),
		},
	})
}

// secretAction handles POST .../secrets/{secret}:addVersion (and
// {secret}:disable/:enable-style actions are not required).
func (s *secretManagerService) secretAction(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	rest := strings.Trim(r.PathValue("rest"), "/")
	id, action, ok := strings.Cut(rest, ":")
	if !ok || strings.Contains(id, "/") {
		notFound(w, "unknown secret action: "+rest)
		return
	}
	name := secretName(project, id)
	switch action {
	case "addVersion":
		row, _ := s.getPrimary(r.Context(), "gcp_secrets", name)
		if row == nil {
			notFound(w, fmt.Sprintf("secret %s not found", name))
			return
		}
		body, err := readJSONBody(r)
		if err != nil {
			badRequest(w, "invalid JSON body: "+err.Error())
			return
		}
		dataB64 := str(obj(body, "payload"), "data")
		data, derr := base64.StdEncoding.DecodeString(dataB64)
		if derr != nil && dataB64 != "" {
			badRequest(w, "payload.data is not valid base64")
			return
		}
		versions, err := s.versionRows(r.Context(), name)
		if err != nil {
			internalErr(w, "add version: "+err.Error())
			return
		}
		next := 1
		if len(versions) > 0 {
			if n, cerr := strconv.Atoi(versions[len(versions)-1].Version); cerr == nil {
				next = n + 1
			}
		}
		v := versionRow{
			Version:   strconv.Itoa(next),
			Data:      data,
			State:     "ENABLED",
			CreatedAt: s.now(r.Context()),
		}
		if _, err := s.store().DB().Exec(s.store().Rebind(
			`INSERT INTO gcp_secret_versions(workspace, secret, version, data, state, created_at)
			 VALUES (?, ?, ?, ?, ?, ?)`), workspacectx.From(r.Context()), name, v.Version, v.Data, v.State, v.CreatedAt); err != nil {
			internalErr(w, "add version: "+err.Error())
			return
		}
		// Refresh the registry attributes with the latest version marker.
		attrs := decodeAttrs(row.Attributes)
		attrs["latestVersion"] = next
		_ = s.putPrimary(r.Context(), "gcp_secrets", name, row.Region, mustJSON(attrs), nil, nil)
		s.register(r.Context(), "secretmanager", "secret", name, row.Region, attrs)
		writeJSON(w, http.StatusOK, versionJSON(name, v))
	default:
		notFound(w, "unknown secret action: "+rest)
	}
}

func (s *secretManagerService) deleteSecret(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	rest := strings.Trim(r.PathValue("rest"), "/")
	parts := strings.Split(rest, "/")
	name := secretName(project, parts[0])
	if len(parts) == 3 && parts[1] == "versions" {
		res, err := s.store().DB().Exec(s.store().Rebind(
			`DELETE FROM gcp_secret_versions WHERE workspace = ? AND secret = ? AND version = ?`), workspacectx.From(r.Context()), name, parts[2])
		if err != nil {
			internalErr(w, "delete version: "+err.Error())
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			notFound(w, fmt.Sprintf("version %s of %s not found", parts[2], name))
			return
		}
		writeJSON(w, http.StatusOK, versionJSON(name, versionRow{Version: parts[2], State: "DESTROYED", CreatedAt: s.now(r.Context())}))
		return
	}
	if len(parts) != 1 {
		notFound(w, "unknown secret path: "+rest)
		return
	}
	if row, _ := s.getPrimary(r.Context(), "gcp_secrets", name); row == nil {
		notFound(w, fmt.Sprintf("secret %s not found", name))
		return
	}
	_, _ = s.store().DB().Exec(s.store().Rebind(
		`DELETE FROM gcp_secret_versions WHERE workspace = ? AND secret = ?`), workspacectx.From(r.Context()), name)
	if err := s.deletePrimary(r.Context(), "gcp_secrets", name); err != nil {
		internalErr(w, "delete secret: "+err.Error())
		return
	}
	s.deregister(r.Context(), "secretmanager", "secret", name)
	writeJSON(w, http.StatusOK, map[string]any{})
}
