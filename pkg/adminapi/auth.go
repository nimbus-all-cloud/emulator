package adminapi

// Auth & RBAC glue (SPEC-PHASE2 §1, branch `auth`). The implementation lives
// in internal/auth; this file binds it into the admin API with two hooks
// consulted by adminapi.go:
//
//   - authMounts(d): the /auth/*, /users, /tokens route table (registered by
//     Router; handlers answer 404 while auth is disabled).
//   - authGuard(d, next): the /api/v1-wide authentication + RBAC middleware
//     (applied by MountAll; pass-through while auth is disabled).
//
// With NIMBUS_AUTH unset and no settings.auth_enabled flag, both hooks are
// behavior-preserving no-ops. The official image sets NIMBUS_AUTH=1.

import (
	"net/http"
	"sync"

	"github.com/nimbus-all-cloud/emulator/pkg/auth"
)

// authServices memoizes one *auth.Service per store so the guard, the auth
// route handlers and the provider interceptor share enabled/session-secret/
// OIDD-discovery caches.
var authServices sync.Map // *db.Store -> *auth.Service

func authService(d Deps) *auth.Service {
	if v, ok := authServices.Load(d.Store); ok {
		return v.(*auth.Service)
	}
	svc := auth.NewService(d.Store, d.Logger)
	actual, _ := authServices.LoadOrStore(d.Store, svc)
	return actual.(*auth.Service)
}

// authMounts converts auth.Service mounts to adminapi mounts for Router.
func authMounts(d Deps) []Mount {
	var out []Mount
	for _, m := range authService(d).Mounts() {
		out = append(out, Mount{Pattern: m.Pattern, Handler: m.Handler})
	}
	return out
}

// authGuard wraps the admin API mux with auth/RBAC enforcement. With auth
// disabled requests pass through untouched.
func authGuard(d Deps, next http.Handler) http.Handler {
	return authService(d).Guard(next)
}
