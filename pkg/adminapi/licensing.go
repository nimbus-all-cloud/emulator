package adminapi

import (
	"net/http"
	"strings"

	"github.com/nimbus-all-cloud/emulator/pkg/licensing"
)

// licenseGuard is the single commercial entitlement boundary for both core
// admin routes and extension muxes. It sees paths stripped of /api/v1.
func licenseGuard(d Deps, next http.Handler) http.Handler {
	if d.License == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		feature := licensing.RequiredFeature(r.URL.Path)
		// The built-in default workspace remains part of Community. Paid
		// entitlement begins when callers mutate/create named workspaces.
		workspacePath := strings.Trim(strings.TrimSpace(r.URL.Path), "/")
		communityWorkspaceRead := workspacePath == "workspaces" || workspacePath == "workspaces/default" ||
			strings.HasPrefix(workspacePath, "workspaces/default/")
		if feature == licensing.FeatureWorkspaces && (r.Method == http.MethodGet || r.Method == http.MethodHead) && communityWorkspaceRead {
			feature = ""
		}
		authorizationMethod := r.Method
		// Authentic expired Enterprise customers must still be able to sign in
		// through SAML to reach their read/export/cleanup surfaces. Treat the
		// SAML protocol exchange as recovery access, not a paid state mutation.
		if feature == licensing.FeatureIdentity && strings.HasPrefix(r.URL.Path, "/auth/saml/") {
			authorizationMethod = http.MethodGet
		}
		decision := d.License.Authorize(feature, authorizationMethod)
		if feature == licensing.FeatureWorkspaces && r.Method == http.MethodPost &&
			(strings.TrimSuffix(r.URL.Path, "/") == "/workspaces") && decision.Allowed {
			var currentNamed int
			err := d.Store.DB().QueryRow(`SELECT COUNT(*) FROM workspaces WHERE name <> 'default'`).Scan(&currentNamed)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "workspace license limit lookup failed")
				return
			}
			decision = d.License.AuthorizeWorkspaceCreate(currentNamed)
		}
		writeLicenseHeaders(w, decision)
		if decision.Allowed {
			next.ServeHTTP(w, r)
			return
		}
		writeLicenseDenied(w, decision)
	})
}

func writeLicenseHeaders(w http.ResponseWriter, decision licensing.Decision) {
	if decision.Status.State != "" {
		w.Header().Set("X-Nimbus-License-State", string(decision.Status.State))
	}
	if decision.Warn {
		w.Header().Set("Warning", `299 Nimbus "`+decision.Message+`"`)
		w.Header().Set("X-Nimbus-License-Warning", decision.Code)
	}
}

func writeLicenseDenied(w http.ResponseWriter, decision licensing.Decision) {
	writeJSON(w, http.StatusPaymentRequired, map[string]any{
		"error":       decision.Code,
		"message":     decision.Message,
		"feature":     decision.Feature,
		"tier":        decision.Status.Tier,
		"state":       decision.Status.State,
		"enforcement": decision.Status.Enforcement,
		"docs":        "/docs/licensing",
	})
}
