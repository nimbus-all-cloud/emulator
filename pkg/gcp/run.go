package gcp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

// runService implements SPEC §7 Cloud Run (v2): services CRUD with
// generated URLs and generated revision names.
type runService struct {
	base
}

func newRunService(b base) *runService { return &runService{base: b} }

func (s *runService) Name() string { return "run" }
func (s *runService) Migrations() []db.Migration {
	return runMigrations(s.store())
}

func (s *runService) RegisterHTTP(mux *http.ServeMux) {
	p := "/v2/projects/{project}/locations/{location}/services"
	mux.HandleFunc("POST "+p, s.createService)
	mux.HandleFunc("GET "+p, s.listServices)
	mux.HandleFunc("GET "+p+"/{service}", s.getService)
	mux.HandleFunc("DELETE "+p+"/{service}", s.deleteService)
	mux.HandleFunc("GET "+p+"/{service}/revisions", s.listRevisions)
}

func runName(project, location, id string) string {
	return fmt.Sprintf("projects/%s/locations/%s/services/%s",
		normalizeProject(project), location, id)
}

// runURL builds the recorded service URL https://{name}-{hash}.run.app
// (SPEC §7). The hash is deterministic per project/location/name.
func runURL(project, location, id string) string {
	sum := sha256.Sum256([]byte(project + "/" + location + "/" + id))
	return fmt.Sprintf("https://%s-%s.run.app", id, hex.EncodeToString(sum[:])[:8])
}

func revisionName(service string, n int) string {
	_, id := splitResourceName(service)
	return fmt.Sprintf("%s-%05d-%s", id, n, shortID()[:3])
}

// runJSON renders a v2 Service resource from a primary row (addendum A
// overlay for externally imported minimal rows).
func runJSON(row *primaryRow) map[string]any {
	attrs := decodeAttrs(row.Attributes)
	out := map[string]any{}
	for k, v := range attrs {
		out[k] = v
	}
	out["name"] = row.Name
	if _, ok := out["uri"]; !ok {
		parts := strings.Split(row.Name, "/")
		if len(parts) == 6 {
			out["uri"] = runURL(parts[1], parts[3], parts[5])
		}
	}
	if _, ok := out["createTime"]; !ok {
		out["createTime"] = row.CreatedAt
	}
	if _, ok := out["updateTime"]; !ok {
		out["updateTime"] = row.UpdatedAt
	}
	if _, ok := out["generation"]; !ok {
		out["generation"] = "1"
	}
	if _, ok := out["reconciling"]; !ok {
		out["reconciling"] = false
	}
	return out
}

func (s *runService) createService(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	location := r.PathValue("location")
	body, err := readJSONBody(r)
	if err != nil {
		badRequest(w, "invalid JSON body: "+err.Error())
		return
	}
	id := r.URL.Query().Get("serviceId")
	if id == "" {
		_, id = splitResourceName(str(body, "name"))
	}
	if id == "" {
		badRequest(w, "serviceId query parameter or body name is required")
		return
	}
	name := runName(project, location, id)
	if existing, _ := s.getPrimary(r.Context(), "gcp_run_services", name); existing != nil {
		alreadyExists(w, fmt.Sprintf("service %s already exists", name))
		return
	}
	now := s.now(r.Context())
	rev := name + "/revisions/" + revisionName(name, 1)
	attrs := map[string]any{}
	for k, v := range body {
		attrs[k] = v
	}
	attrs["name"] = name
	attrs["uri"] = runURL(project, location, id)
	attrs["createTime"] = now
	attrs["updateTime"] = now
	attrs["creator"] = "nimbus@nimbus-project.iam.gserviceaccount.com"
	attrs["latestCreatedRevision"] = rev
	attrs["latestReadyRevision"] = rev
	attrs["reconciling"] = false
	attrs["generation"] = "1"
	attrs["revisions"] = []any{map[string]any{
		"name":       rev,
		"uri":        attrs["uri"],
		"createTime": now,
	}}
	if err := s.putPrimary(r.Context(), "gcp_run_services", name, location, mustJSON(attrs),
		[]string{"project", "location"}, []any{project, location}); err != nil {
		internalErr(w, "create service: "+err.Error())
		return
	}
	s.register(r.Context(), "run", "run_service", name, location, attrs)
	row, _ := s.getPrimary(r.Context(), "gcp_run_services", name)
	writeJSON(w, http.StatusOK, runJSON(row))
}

func (s *runService) listServices(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	location := r.PathValue("location")
	rows, err := s.listPrimary(r.Context(), "gcp_run_services", `project = ? AND location = ?`, project, location)
	if err != nil {
		internalErr(w, "list services: "+err.Error())
		return
	}
	out := []any{}
	for i := range rows {
		out = append(out, runJSON(&rows[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"services": out})
}

func (s *runService) getService(w http.ResponseWriter, r *http.Request) {
	name := runName(normalizeProject(r.PathValue("project")), r.PathValue("location"), r.PathValue("service"))
	row, err := s.getPrimary(r.Context(), "gcp_run_services", name)
	if err != nil {
		internalErr(w, "get service: "+err.Error())
		return
	}
	if row == nil {
		notFound(w, fmt.Sprintf("service %s not found", name))
		return
	}
	writeJSON(w, http.StatusOK, runJSON(row))
}

func (s *runService) deleteService(w http.ResponseWriter, r *http.Request) {
	name := runName(normalizeProject(r.PathValue("project")), r.PathValue("location"), r.PathValue("service"))
	row, err := s.getPrimary(r.Context(), "gcp_run_services", name)
	if err != nil {
		internalErr(w, "delete service: "+err.Error())
		return
	}
	if row == nil {
		notFound(w, fmt.Sprintf("service %s not found", name))
		return
	}
	if err := s.deletePrimary(r.Context(), "gcp_run_services", name); err != nil {
		internalErr(w, "delete service: "+err.Error())
		return
	}
	s.deregister(r.Context(), "run", "run_service", name)
	writeJSON(w, http.StatusOK, runJSON(row))
}

// listRevisions returns the generated revision list recorded at create time
// (SPEC §7: revisions listed, generated revision names).
func (s *runService) listRevisions(w http.ResponseWriter, r *http.Request) {
	name := runName(normalizeProject(r.PathValue("project")), r.PathValue("location"), r.PathValue("service"))
	row, err := s.getPrimary(r.Context(), "gcp_run_services", name)
	if err != nil {
		internalErr(w, "list revisions: "+err.Error())
		return
	}
	if row == nil {
		notFound(w, fmt.Sprintf("service %s not found", name))
		return
	}
	attrs := decodeAttrs(row.Attributes)
	revs, _ := attrs["revisions"].([]any)
	if revs == nil {
		revs = []any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisions": revs})
}
