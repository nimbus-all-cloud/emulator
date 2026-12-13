// Package adminapi implements the REST API consumed by the dashboard
// (SPEC §8.3), plus OpenAPI/Swagger delivery. Extension points:
//
//   - Deps.Extra: extra mounts applied by Router without touching this file.
//   - RegisterExtra: add a route to a mux returned by Router.
//   - Deps.ResourceDeleters: app-scoped provider lifecycle cleanup for single
//     and bulk DELETE /api/v1/resources operations.
//   - RegisterDeleter: legacy compatibility hook for external integrations.
//   - IsEnabled: service on/off switch consulted by the gateway.
//
// Mounting is documented in INTEGRATION.md.
package adminapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/dockerx"
	"github.com/nimbus-all-cloud/emulator/pkg/featuregate"
	"github.com/nimbus-all-cloud/emulator/pkg/licensing"
	buildversion "github.com/nimbus-all-cloud/emulator/pkg/version"
)

// Version is the running build version reported by /health.
var Version = buildversion.Current

// Deps are the admin API dependencies.
type Deps struct {
	Store  *db.Store
	Docker *dockerx.Client
	Logger *slog.Logger
	// ResourceDeleters is scoped to this app instance. Services use it to
	// clean provider-specific rows and external runtimes before the canonical
	// resource registry row is removed by the admin API.
	ResourceDeleters map[string]ResourceDeleterFunc
	// License centralizes commercial entitlement policy. Nil preserves the
	// historical open behavior for package-level/unit harnesses.
	License *licensing.Enforcer
	// Features evaluates presentation feature flags (Flagsmith-backed when configured).
	Features featuregate.Gate

	Version   string    // overrides package Version when set
	StartedAt time.Time // process start, for uptime_s; zero = now

	// ServiceCounts maps provider → number of registered emulation services.
	ServiceCounts map[string]int
	// ServiceCatalog is the runtime provider/service catalog. Nil retains the
	// built-in static catalog for package-level harnesses.
	ServiceCatalog map[string][]string

	// Ready performs the dependency/migration readiness check. Health remains
	// a process liveness endpoint; readiness may return 503 during dependency
	// failure without restarting an otherwise healthy process.
	Ready func(context.Context) error

	// Extra routes mounted by Router (extension point for later stages).
	Extra []Mount
}

// Mount binds an additional Go 1.22 ServeMux pattern to a handler.
// Patterns are relative to /api/v1 (e.g. "GET /resources").
type Mount struct {
	Pattern string
	Handler http.Handler
}

// RegisterExtra adds a route to a mux previously returned by Router.
// Later stages may use it to add endpoints without restructuring this package.
func RegisterExtra(mux *http.ServeMux, pattern string, h http.Handler) {
	mux.Handle(pattern, h)
}

// Router returns the admin API mux with paths RELATIVE to /api/v1
// (mount it with http.StripPrefix("/api/v1", adminapi.Router(deps))).
// OpenAPI and Swagger docs are separate root-level handlers — see
// OpenAPIHandler, SwaggerHandler, and MountAll.
func Router(d Deps) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", d.handleHealth)
	mux.HandleFunc("GET /ready", d.handleReady)
	mux.HandleFunc("GET /features", d.handleFeatures)
	mux.HandleFunc("GET /resources", d.handleListResources)
	mux.HandleFunc("DELETE /resources", d.handleDeleteResources)
	mux.HandleFunc("GET /resources/{id...}", d.handleGetResource)
	mux.HandleFunc("DELETE /resources/{id...}", d.handleDeleteResource)
	mux.HandleFunc("GET /links", d.handleLinks)
	mux.HandleFunc("GET /audit", d.handleAudit)
	mux.HandleFunc("GET /requests", d.handleListRequests)
	mux.HandleFunc("DELETE /requests", d.handleClearRequests)
	mux.HandleFunc("GET /requests/stream", d.handleStreamRequests)
	mux.HandleFunc("GET /analytics/requests", d.handleRequestAnalytics)
	mux.HandleFunc("GET /services", d.handleServices)
	mux.HandleFunc("POST /services/{provider}/{service}/toggle", d.handleToggleService)
	mux.HandleFunc("GET /settings", d.handleGetSettings)
	mux.HandleFunc("PUT /settings", d.handlePutSettings)
	mux.HandleFunc("GET /regions", d.handleRegions)
	mux.HandleFunc("GET /workspaces", d.handleListWorkspaces)
	mux.HandleFunc("POST /workspaces", d.handleCreateWorkspace)
	mux.HandleFunc("GET /workspaces/{name}", d.handleGetWorkspace)
	mux.HandleFunc("PATCH /workspaces/{name}", d.handleUpdateWorkspace)
	mux.HandleFunc("DELETE /workspaces/{name}", d.handleDeleteWorkspace)
	mux.HandleFunc("GET /workspaces/{name}/members", d.handleWorkspaceMembers)
	mux.HandleFunc("PUT /workspaces/{name}/members/{username}", d.handlePutWorkspaceMember)
	mux.HandleFunc("DELETE /workspaces/{name}/members/{username}", d.handleDeleteWorkspaceMember)
	mux.HandleFunc("GET /workspaces/{name}/services", d.handleWorkspaceServices)
	mux.HandleFunc("PUT /workspaces/{name}/services/{provider}/{service}", d.handlePutWorkspaceService)
	for _, m := range d.Extra {
		if m.Pattern == "" || m.Handler == nil {
			continue
		}
		mux.Handle(m.Pattern, m.Handler)
	}
	// Auth & RBAC routes (SPEC-PHASE2 §1; 404 while auth is disabled).
	for _, m := range authMounts(d) {
		mux.Handle(m.Pattern, m.Handler)
	}
	return mux
}

// MountAll mounts the admin API plus the documentation endpoints onto a
// root-level mux: /api/v1/..., GET /openapi.yaml, GET /swagger. This is the
// single call cmd/server needs for the whole §8.3 surface.
func MountAll(root *http.ServeMux, d Deps) {
	// authGuard enforces auth/RBAC across /api/v1 when enabled; it is a
	// pass-through while NIMBUS_AUTH is unset and auth_enabled is false (the
	// official container sets NIMBUS_AUTH=1).
	root.Handle("/api/v1/", http.StripPrefix("/api/v1", authGuard(d, licenseGuard(d, mutationAudit(d, Router(d))))))
	root.HandleFunc("GET /openapi.yaml", OpenAPIHandler)
	root.HandleFunc("GET /swagger", SwaggerHandler)
}

// ProtectRoot applies the same auth, strict-workspace, RBAC, and mutation
// audit boundary to extension handlers whose routes are registered with full
// /api/v1 paths (pods, chaos, Terraform, cost, and licensing).
func ProtectRoot(d Deps, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originalPath := r.URL.Path
		stripped := r.Clone(r.Context())
		u := *r.URL
		u.Path = strings.TrimPrefix(originalPath, "/api/v1")
		if u.Path == "" {
			u.Path = "/"
		}
		stripped.URL = &u
		final := http.HandlerFunc(func(w http.ResponseWriter, scoped *http.Request) {
			restored := scoped.Clone(scoped.Context())
			restoredURL := *scoped.URL
			restoredURL.Path = originalPath
			restored.URL = &restoredURL
			next.ServeHTTP(w, restored)
		})
		authGuard(d, licenseGuard(d, mutationAudit(d, final))).ServeHTTP(w, stripped)
	})
}

type providerHealth struct {
	Services  int `json:"services"`
	Resources int `json:"resources"`
}

type healthResponse struct {
	Status          string                    `json:"status"`
	Version         string                    `json:"version"`
	DockerAvailable bool                      `json:"docker_available"`
	UptimeS         float64                   `json:"uptime_s"`
	Providers       map[string]providerHealth `json:"providers"`
}

func (d Deps) handleReady(w http.ResponseWriter, r *http.Request) {
	if d.Ready != nil {
		if err := d.Ready(r.Context()); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"status": "not_ready", "error": err.Error(),
			})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (d Deps) handleHealth(w http.ResponseWriter, r *http.Request) {
	version := d.Version
	if version == "" {
		version = Version
	}
	start := d.StartedAt
	if start.IsZero() {
		start = time.Now()
	}
	resourceCounts := map[string]int{}
	if d.Store != nil {
		if counts, err := d.Store.CountResourcesByProviderContext(r.Context()); err == nil {
			resourceCounts = counts
		} else if d.Logger != nil {
			d.Logger.Warn("adminapi: count resources failed", "err", err)
		}
	}
	providers := map[string]providerHealth{}
	providerNames := map[string]bool{"aws": true, "azure": true, "gcp": true}
	for provider := range d.ServiceCounts {
		providerNames[provider] = true
	}
	for p := range providerNames {
		providers[p] = providerHealth{
			Services:  d.ServiceCounts[p],
			Resources: resourceCounts[p],
		}
	}
	writeJSON(w, http.StatusOK, healthResponse{
		Status:          "ok",
		Version:         version,
		DockerAvailable: d.Docker != nil && d.Docker.Available(),
		UptimeS:         time.Since(start).Seconds(),
		Providers:       providers,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
