// Package webui serves the embedded operational dashboard and its recovery
// headless mode. The public landing page and curated documentation remain an
// independently deployable application under apps/site.
//
//   - Production builds embed apps/emulator/dashboard/dist.
//   - GET / redirects to the dashboard by default.
//   - GET /docs* redirects to NIMBUS_SITE_URL at runtime.
//   - Client-side routing fallback serves index.html for /dashboard*, /login,
//     and the standalone /conformance portal so React Router can resolve cold loads.
//   - Source-only builds without generated assets show an actionable fallback.
//
// Stdlib only.
package webui

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/nimbus-all-cloud/emulator/dashboard"
)

// placeholderMarker also recognizes placeholders from older source releases.
const placeholderMarker = "nimbus-frontend-placeholder"

const defaultPublicDocsURL = "https://github.com/nimbus-all-cloud/site/tree/main/docs"

// spaPrefixes are the client-side route roots that must fall back to
// index.html (SPEC §9).
var spaPrefixes = []string{"/dashboard", "/login", "/conformance"}

// Options preserves the presentation route contract. Provider and admin
// API behavior is intentionally outside this package and cannot be gated here.
type Options struct {
	// DashboardEnabled resolves the current dashboard availability per
	// request. The owning app supplies it from its feature gate so a
	// Flagsmith-backed gate can toggle the dashboard without a rebuild or
	// restart. A nil resolver defaults to enabled.
	DashboardEnabled func() bool
}

// Handler returns the web UI handler. Mount it at the root AFTER the admin
// API and provider routers (it 404s anything it does not own).
func Handler(opts Options) http.Handler {
	dist, err := fs.Sub(dashboard.Dist, "dist")
	if err != nil {
		// Cannot happen with a valid embed, but degrade gracefully.
		dist = nil
	}
	h := &handler{
		dist:             dist,
		built:            spaBuilt(dist),
		dashboardEnabled: opts.DashboardEnabled,
		publicSiteURL:    normalizePublicSiteURL(os.Getenv("NIMBUS_SITE_URL")),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", h.serveRoot)
	mux.HandleFunc("GET /docs", h.redirectDocs)
	mux.HandleFunc("GET /docs/", h.redirectDocs)
	for _, p := range spaPrefixes {
		mux.HandleFunc("GET "+p, h.serveSPA)     // exact, avoids the /x → /x/ redirect
		mux.HandleFunc("GET "+p+"/", h.serveSPA) // subtree fallback for nested routes
	}
	mux.HandleFunc("GET /", h.serveStaticOr404)
	return mux
}

func normalizePublicSiteURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return ""
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return strings.TrimRight(parsed.String(), "/")
}

type handler struct {
	dist             fs.FS
	built            bool
	dashboardEnabled func() bool
	publicSiteURL    string
}

// dashboardOn reports whether the embedded dashboard should serve. A nil
// resolver defaults to enabled so static source builds keep the historical
// behavior until the owning app supplies a live gate.
func (h *handler) dashboardOn() bool {
	return h.dashboardEnabled == nil || h.dashboardEnabled()
}

func spaBuilt(dist fs.FS) bool {
	if dist == nil {
		return false
	}
	data, err := fs.ReadFile(dist, "index.html")
	if err != nil {
		return false
	}
	return len(bytes.TrimSpace(data)) > 0 && !strings.Contains(string(data), placeholderMarker)
}

func (h *handler) serveRoot(w http.ResponseWriter, r *http.Request) {
	if h.dashboardOn() {
		http.Redirect(w, r, "/dashboard", http.StatusTemporaryRedirect)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"name":              "Nimbus",
		"status":            "ok",
		"mode":              "headless",
		"dashboard_enabled": false,
		"health":            "/api/v1/health",
		"docs":              "/docs",
	})
}

func (h *handler) redirectDocs(w http.ResponseWriter, r *http.Request) {
	target := defaultPublicDocsURL
	if h.publicSiteURL != "" {
		target = h.publicSiteURL + r.URL.Path
	}
	http.Redirect(w, r, target, http.StatusTemporaryRedirect)
}

// serveSPA serves the embedded route or explains that frontend assets have not
// yet been built in this source checkout.
func (h *handler) serveSPA(w http.ResponseWriter, r *http.Request) {
	if !h.dashboardOn() {
		writeJSONError(w, http.StatusNotFound, "dashboard disabled")
		return
	}
	if !h.built {
		h.serveNotIncluded(w)
		return
	}
	data, err := fs.ReadFile(h.dist, "index.html")
	if err != nil {
		h.serveNotIncluded(w)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(data)
}

// serveStaticOr404 serves real files from dist (e.g. /assets/index-abc.js)
// and 404s everything else so provider routing and the admin API are never
// shadowed by this handler.
func (h *handler) serveStaticOr404(w http.ResponseWriter, r *http.Request) {
	if !h.dashboardOn() {
		writeJSONError(w, http.StatusNotFound, "dashboard disabled")
		return
	}
	if !h.built {
		h.serveNotIncluded(w)
		return
	}
	name := path.Clean(strings.TrimPrefix(r.URL.Path, "/"))
	if name == "." || name == "/" || strings.HasPrefix(name, "..") {
		h.serveSPA(w, r)
		return
	}
	f, err := h.dist.Open(name)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "not found")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		writeJSONError(w, http.StatusNotFound, "not found")
		return
	}
	data, err := io.ReadAll(f)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "not found")
		return
	}
	ctype := mime.TypeByExtension(path.Ext(name))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ctype)
	// Vite assets are content-hashed; cache them aggressively.
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), bytes.NewReader(data))
}

func (h *handler) serveNotIncluded(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(notIncludedPage))
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write([]byte(`{"error":"` + msg + `"}`))
}

const notIncludedPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>Nimbus — dashboard assets not built</title>
<style>
  :root { color-scheme: light dark; }
  body { margin: 0; min-height: 100vh; display: flex; align-items: center; justify-content: center;
         font-family: Inter, ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif;
         background: #fafaf9; color: #292524; }
  .card { max-width: 34rem; margin: 1.5rem; padding: 2rem; background: #fff;
          border: 1px solid #e7e5e4; border-radius: 0.75rem; box-shadow: 0 1px 2px rgba(0,0,0,.05); }
  h1 { margin: 0 0 .5rem; font-size: 1.25rem; }
  p { color: #57534e; line-height: 1.6; margin: .5rem 0; }
  code { font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .85rem;
         background: #f5f5f4; border: 1px solid #e7e5e4; border-radius: .375rem; padding: .1rem .35rem; }
  pre { background: #1c1917; color: #e7e5e4; border-radius: .5rem; padding: .9rem 1rem;
        font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: .85rem;
        overflow-x: auto; }
  .logo { font-weight: 600; color: #b45309; letter-spacing: -.01em; }
  @media (prefers-color-scheme: dark) {
    body { background: #0c0a09; color: #e7e5e4; }
    .card { background: #1c1917; border-color: #292524; }
    p { color: #a8a29e; }
    code { background: #292524; border-color: #44403c; }
  }
</style>
</head>
<body>
  <main class="card">
    <h1><span class="logo">Nimbus</span> — dashboard assets not built</h1>
    <p>This source-built server did not contain generated dashboard assets.</p>
    <p>Run <code>npm --prefix dashboard run build</code> before compiling the server,
       use the published Docker image, or set <code>NIMBUS_DASHBOARD_ENABLED=0</code>
       for recovery headless mode.</p>
  </main>
</body>
</html>
`
