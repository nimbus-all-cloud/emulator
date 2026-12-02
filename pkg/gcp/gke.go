package gcp

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

// gkeService implements SPEC §7 GKE (container v1): cluster
// create/get/list/delete. Docker mode provisions a k3s container; the
// fallback reports a simulated RUNNING cluster with a fake endpoint
// (SPEC §8.2).
type gkeService struct {
	base
}

func newGKEService(b base) *gkeService { return &gkeService{base: b} }

func (s *gkeService) Name() string { return "gke" }
func (s *gkeService) Migrations() []db.Migration {
	return gkeMigrations(s.store())
}

func (s *gkeService) RegisterHTTP(mux *http.ServeMux) {
	p := "/v1/projects/{project}/locations/{location}/clusters"
	mux.HandleFunc("POST "+p, s.createCluster)
	mux.HandleFunc("GET "+p, s.listClusters)
	mux.HandleFunc("GET "+p+"/{cluster}", s.getCluster)
	mux.HandleFunc("DELETE "+p+"/{cluster}", s.deleteCluster)
}

func gkeName(project, location, id string) string {
	return fmt.Sprintf("projects/%s/locations/%s/clusters/%s",
		normalizeProject(project), location, id)
}

// gkeJSON renders a container v1 Cluster resource from a primary row
// (addendum A overlay for externally imported minimal rows).
func gkeJSON(row *primaryRow) map[string]any {
	attrs := decodeAttrs(row.Attributes)
	out := map[string]any{}
	for k, v := range attrs {
		out[k] = v
	}
	out["name"] = lastSegment(row.Name)
	if _, ok := out["status"]; !ok {
		out["status"] = "RUNNING"
	}
	if _, ok := out["location"]; !ok && row.Region != "" {
		out["location"] = row.Region
	}
	if _, ok := out["createTime"]; !ok {
		out["createTime"] = row.CreatedAt
	}
	return out
}

func lastSegment(name string) string {
	parts := 0
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '/' {
			parts = i + 1
			break
		}
	}
	return name[parts:]
}

func (s *gkeService) createCluster(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	location := r.PathValue("location")
	body, err := readJSONBody(r)
	if err != nil {
		badRequest(w, "invalid JSON body: "+err.Error())
		return
	}
	// v1 create wraps the cluster in {"cluster": {...}}.
	clusterBody := obj(body, "cluster")
	if len(clusterBody) == 0 {
		clusterBody = body
	}
	id := str(clusterBody, "name")
	if id == "" {
		badRequest(w, "cluster name is required")
		return
	}
	name := gkeName(project, location, id)
	if existing, _ := s.getPrimary(r.Context(), "gcp_gke_clusters", name); existing != nil {
		alreadyExists(w, fmt.Sprintf("cluster %s already exists", name))
		return
	}
	now := s.now(r.Context())
	attrs := map[string]any{}
	for k, v := range clusterBody {
		attrs[k] = v
	}
	attrs["name"] = id
	attrs["location"] = location
	attrs["createTime"] = now
	attrs["status"] = "RUNNING"
	attrs["currentMasterVersion"] = strOr(clusterBody, "initialClusterVersion", "1.29.2-gke.1000")
	attrs["currentNodeVersion"] = attrs["currentMasterVersion"]
	if _, ok := attrs["nodePools"]; !ok {
		attrs["nodePools"] = []any{map[string]any{
			"name": "default-pool", "status": "RUNNING",
			"config": map[string]any{"machineType": "e2-medium"},
		}}
	}

	// Docker mode: k3s container; otherwise simulated with a fake endpoint.
	simulated := true
	if d := s.deps.Docker; d != nil && d.Available() {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		port, perr := d.AllocPort()
		if perr == nil {
			cid, cerr := d.RunK3s(ctx, "nimbus-gke-"+id, port)
			if cerr == nil {
				simulated = false
				attrs["simulated"] = false
				attrs["containerId"] = cid
				attrs["endpoint"] = fmt.Sprintf("127.0.0.1:%d", port)
			} else {
				s.log().Warn("gcp: gke k3s failed readiness; simulated", "cluster", id, "err", cerr)
			}
		} else {
			s.log().Warn("gcp: gke port allocation failed; simulated", "cluster", id, "err", perr)
		}
	}
	if simulated {
		attrs["simulated"] = true
		if _, ok := attrs["endpoint"]; !ok {
			attrs["endpoint"] = fmt.Sprintf("10.%d.%d.%d", len(id)%250+1, len(name)%250+1, len(project)%250+1)
		}
	}

	if err := s.putPrimary(r.Context(), "gcp_gke_clusters", name, location, mustJSON(attrs),
		[]string{"project", "location"}, []any{project, location}); err != nil {
		internalErr(w, "create cluster: "+err.Error())
		return
	}
	s.register(r.Context(), "gke", "gke_cluster", name, location, attrs)
	row, _ := s.getPrimary(r.Context(), "gcp_gke_clusters", name)
	writeJSON(w, http.StatusOK, gkeJSON(row))
}

func (s *gkeService) listClusters(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	location := r.PathValue("location")
	where := `project = ?`
	args := []any{project}
	if location != "-" {
		where += ` AND location = ?`
		args = append(args, location)
	}
	rows, err := s.listPrimary(r.Context(), "gcp_gke_clusters", where, args...)
	if err != nil {
		internalErr(w, "list clusters: "+err.Error())
		return
	}
	out := []any{}
	for i := range rows {
		out = append(out, gkeJSON(&rows[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"clusters": out})
}

func (s *gkeService) getCluster(w http.ResponseWriter, r *http.Request) {
	name := gkeName(normalizeProject(r.PathValue("project")), r.PathValue("location"), r.PathValue("cluster"))
	row, err := s.getPrimary(r.Context(), "gcp_gke_clusters", name)
	if err != nil {
		internalErr(w, "get cluster: "+err.Error())
		return
	}
	if row == nil {
		notFound(w, fmt.Sprintf("cluster %s not found", name))
		return
	}
	writeJSON(w, http.StatusOK, gkeJSON(row))
}

func (s *gkeService) deleteCluster(w http.ResponseWriter, r *http.Request) {
	name := gkeName(normalizeProject(r.PathValue("project")), r.PathValue("location"), r.PathValue("cluster"))
	row, err := s.deleteClusterResource(r.Context(), name)
	if err != nil {
		internalErr(w, "delete cluster: "+err.Error())
		return
	}
	if row == nil {
		notFound(w, fmt.Sprintf("cluster %s not found", name))
		return
	}
	s.deregister(r.Context(), "gke", "gke_cluster", name)
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "status": "DONE"})
}

// DeleteResource implements gateway.ResourceDeleter for dashboard/admin
// deletion. It removes the workspace-scoped GKE row and its Docker K3s child;
// adminapi removes the canonical registry row after this succeeds.
func (s *gkeService) DeleteResource(ctx context.Context, typ, name string) error {
	if typ != "gke_cluster" {
		return nil
	}
	_, err := s.deleteClusterResource(ctx, name)
	return err
}

func (s *gkeService) deleteClusterResource(ctx context.Context, name string) (*primaryRow, error) {
	row, err := s.getPrimary(ctx, "gcp_gke_clusters", name)
	if err != nil || row == nil {
		return row, err
	}
	attrs := decodeAttrs(row.Attributes)
	if cid := str(attrs, "containerId"); cid != "" {
		d := s.deps.Docker
		if d == nil || !d.Available() {
			return row, fmt.Errorf("Docker unavailable while removing K3s container %s", cid)
		}
		cleanupCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := d.StopRemove(cleanupCtx, cid); err != nil {
			return row, fmt.Errorf("remove K3s container %s: %w", cid, err)
		}
	}
	if err := s.deletePrimary(ctx, "gcp_gke_clusters", name); err != nil {
		return row, err
	}
	return row, nil
}
