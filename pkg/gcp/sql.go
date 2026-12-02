package gcp

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/dockerx"
)

// sqlService implements SPEC §7 Cloud SQL (sqladmin v1beta4): postgres
// instance insert/get/list/delete. Docker mode starts a postgres container;
// the fallback reports a simulated RUNNABLE instance (SPEC §8.2).
type sqlService struct {
	base
}

func newSQLService(b base) *sqlService { return &sqlService{base: b} }

func (s *sqlService) Name() string { return "sql" }
func (s *sqlService) Migrations() []db.Migration {
	return sqlMigrations(s.store())
}

const postgresImage = "postgres:16-alpine"

func (s *sqlService) RegisterHTTP(mux *http.ServeMux) {
	for _, p := range []string{"/sql/v1beta4/projects/{project}/instances", "/v1beta4/projects/{project}/instances"} {
		mux.HandleFunc("POST "+p, s.insertInstance)
		mux.HandleFunc("GET "+p, s.listInstances)
		mux.HandleFunc("GET "+p+"/{instance}", s.getInstance)
		mux.HandleFunc("DELETE "+p+"/{instance}", s.deleteInstance)
	}
}

// sqlJSON renders a v1beta4 DatabaseInstance resource from a primary row
// (addendum A overlay for externally imported minimal rows).
func sqlJSON(row *primaryRow) map[string]any {
	attrs := decodeAttrs(row.Attributes)
	out := map[string]any{}
	for k, v := range attrs {
		out[k] = v
	}
	out["name"] = row.Name
	if _, ok := out["kind"]; !ok {
		out["kind"] = "sql#instance"
	}
	if _, ok := out["state"]; !ok {
		out["state"] = "RUNNABLE"
	}
	if _, ok := out["databaseVersion"]; !ok {
		out["databaseVersion"] = "POSTGRES_16"
	}
	if _, ok := out["region"]; !ok && row.Region != "" {
		out["region"] = row.Region
	}
	return out
}

func (s *sqlService) insertInstance(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	body, err := readJSONBody(r)
	if err != nil {
		badRequest(w, "invalid JSON body: "+err.Error())
		return
	}
	name := str(body, "name")
	if name == "" {
		badRequest(w, "instance name is required")
		return
	}
	if existing, _ := s.getPrimary(r.Context(), "gcp_sql_instances", name); existing != nil {
		alreadyExists(w, fmt.Sprintf("instance %s already exists", name))
		return
	}
	region := strOr(body, "region", s.deps.Config.DefaultRegion)
	dbVersion := strOr(body, "databaseVersion", "POSTGRES_16")
	settings := obj(body, "settings")
	tier := strOr(settings, "tier", "db-f1-micro")

	attrs := map[string]any{}
	for k, v := range body {
		attrs[k] = v
	}
	attrs["name"] = name
	attrs["kind"] = "sql#instance"
	attrs["project"] = project
	attrs["region"] = region
	attrs["databaseVersion"] = dbVersion
	attrs["connectionName"] = fmt.Sprintf("%s:%s:%s", project, region, name)
	attrs["backendType"] = "SECOND_GEN"
	attrs["settings"] = map[string]any{"tier": tier}
	attrs["createTime"] = s.now(r.Context())

	// Docker mode: start a real postgres container; otherwise simulate.
	simulated := true
	if d := s.deps.Docker; d != nil && d.Available() {
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		port, perr := d.AllocPort()
		if perr == nil {
			cid, cerr := d.RunContainer(ctx, dockerx.ContainerSpec{
				Image:       postgresImage,
				Name:        "nimbus-sql-" + name,
				ExposedPort: "5432/tcp",
				HostPort:    port,
				Env:         []string{"POSTGRES_PASSWORD=postgres", "POSTGRES_DB=postgres"},
			})
			if cerr == nil {
				simulated = false
				attrs["containerId"] = cid
				attrs["ipAddresses"] = []any{map[string]any{"type": "PRIMARY", "ipAddress": "127.0.0.1"}}
				attrs["port"] = port
			} else {
				s.log().Warn("gcp: sql postgres container start failed; simulated", "instance", name, "err", cerr)
			}
		}
	}
	if simulated {
		attrs["simulated"] = true
		port := 15432
		if d := s.deps.Docker; d != nil {
			if p, perr := d.AllocPort(); perr == nil {
				port = p
			}
		}
		attrs["port"] = port
		attrs["ipAddresses"] = []any{map[string]any{"type": "PRIMARY", "ipAddress": "127.0.0.1"}}
	}
	attrs["state"] = "RUNNABLE"

	if err := s.putPrimary(r.Context(), "gcp_sql_instances", name, region, mustJSON(attrs),
		[]string{"project"}, []any{project}); err != nil {
		internalErr(w, "insert instance: "+err.Error())
		return
	}
	s.register(r.Context(), "sql", "sql_instance", name, region, attrs)
	row, _ := s.getPrimary(r.Context(), "gcp_sql_instances", name)
	writeJSON(w, http.StatusOK, sqlJSON(row))
}

func (s *sqlService) listInstances(w http.ResponseWriter, r *http.Request) {
	project := normalizeProject(r.PathValue("project"))
	rows, err := s.listPrimary(r.Context(), "gcp_sql_instances", "")
	if err != nil {
		internalErr(w, "list instances: "+err.Error())
		return
	}
	out := []any{}
	for i := range rows {
		attrs := decodeAttrs(rows[i].Attributes)
		if p := str(attrs, "project"); p != "" && p != project {
			continue
		}
		out = append(out, sqlJSON(&rows[i]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"kind": "sql#instancesList", "items": out})
}

func (s *sqlService) getInstance(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("instance")
	row, err := s.getPrimary(r.Context(), "gcp_sql_instances", name)
	if err != nil {
		internalErr(w, "get instance: "+err.Error())
		return
	}
	if row == nil {
		notFound(w, fmt.Sprintf("instance %s not found", name))
		return
	}
	writeJSON(w, http.StatusOK, sqlJSON(row))
}

func (s *sqlService) deleteInstance(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("instance")
	row, err := s.deleteInstanceResource(r.Context(), name)
	if err != nil {
		internalErr(w, "delete instance: "+err.Error())
		return
	}
	if row == nil {
		notFound(w, fmt.Sprintf("instance %s not found", name))
		return
	}
	s.deregister(r.Context(), "sql", "sql_instance", name)
	writeJSON(w, http.StatusOK, map[string]any{"kind": "sql#operation", "status": "DONE"})
}

// DeleteResource removes a persistent Cloud SQL child and primary row before
// adminapi removes the canonical registry entry.
func (s *sqlService) DeleteResource(ctx context.Context, typ, name string) error {
	if typ != "sql_instance" {
		return nil
	}
	_, err := s.deleteInstanceResource(ctx, name)
	return err
}

func (s *sqlService) deleteInstanceResource(ctx context.Context, name string) (*primaryRow, error) {
	row, err := s.getPrimary(ctx, "gcp_sql_instances", name)
	if err != nil || row == nil {
		return row, err
	}
	attrs := decodeAttrs(row.Attributes)
	if cid := str(attrs, "containerId"); cid != "" {
		d := s.deps.Docker
		if d == nil || !d.Available() {
			return row, fmt.Errorf("Docker unavailable while removing Cloud SQL container %s", cid)
		}
		cleanupCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := d.StopRemove(cleanupCtx, cid); err != nil {
			return row, fmt.Errorf("remove Cloud SQL container %s: %w", cid, err)
		}
	}
	if err := s.deletePrimary(ctx, "gcp_sql_instances", name); err != nil {
		return row, err
	}
	return row, nil
}
