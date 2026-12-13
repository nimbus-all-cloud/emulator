package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
)

func TestRootRedirectsToEmbeddedDashboard(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://nimbus.local/", nil)
	res := httptest.NewRecorder()
	Handler(Options{DashboardEnabled: func() bool { return true }}).ServeHTTP(res, req)

	if res.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusTemporaryRedirect)
	}
	if got := res.Header().Get("Location"); got != "/dashboard" {
		t.Fatalf("Location = %q, want /dashboard", got)
	}
}

func TestHeadlessModeDoesNotServeDashboardOrAssets(t *testing.T) {
	h := Handler(Options{DashboardEnabled: func() bool { return false }})

	root := httptest.NewRecorder()
	h.ServeHTTP(root, httptest.NewRequest(http.MethodGet, "http://nimbus.local/", nil))
	if root.Code != http.StatusOK {
		t.Fatalf("root status = %d, want %d", root.Code, http.StatusOK)
	}
	if got := root.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("root Cache-Control = %q, want no-store", got)
	}
	var status struct {
		Mode             string `json:"mode"`
		DashboardEnabled bool   `json:"dashboard_enabled"`
	}
	if err := json.Unmarshal(root.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode root response: %v", err)
	}
	if status.Mode != "headless" || status.DashboardEnabled {
		t.Fatalf("root response = %+v, want headless with dashboard disabled", status)
	}

	for _, target := range []string{"/dashboard", "/dashboard/resources", "/login", "/assets/index.js", "/favicon.svg"} {
		t.Run(target, func(t *testing.T) {
			res := httptest.NewRecorder()
			h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "http://nimbus.local"+target, nil))
			if res.Code != http.StatusNotFound {
				t.Fatalf("%s status = %d, want %d", target, res.Code, http.StatusNotFound)
			}
			if got := res.Body.String(); got != "{\"error\":\"dashboard disabled\"}" {
				t.Fatalf("%s body = %q", target, got)
			}
		})
	}
}

func TestDocsRedirectUsesRuntimePublicSiteURL(t *testing.T) {
	t.Setenv("NIMBUS_SITE_URL", "https://www.nimbus.example/")
	req := httptest.NewRequest(http.MethodGet, "http://nimbus.local/docs/quickstart", nil)
	res := httptest.NewRecorder()
	Handler(Options{DashboardEnabled: func() bool { return false }}).ServeHTTP(res, req)

	if res.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusTemporaryRedirect)
	}
	if got := res.Header().Get("Location"); got != "https://www.nimbus.example/docs/quickstart" {
		t.Fatalf("Location = %q", got)
	}
}

func TestPublicSiteURLRequiresHTTPOrigin(t *testing.T) {
	for _, raw := range []string{"", "javascript:alert(1)", "/relative", "ftp://example.com"} {
		if got := normalizePublicSiteURL(raw); got != "" {
			t.Fatalf("normalizePublicSiteURL(%q) = %q", raw, got)
		}
	}
	if got := normalizePublicSiteURL("https://example.com/base/?ignored=1#fragment"); got != "https://example.com/base" {
		t.Fatalf("normalized URL = %q", got)
	}
}

func TestDashboardEnabledEvaluatedOnEveryRequest(t *testing.T) {
	var enabled atomic.Bool
	enabled.Store(true)
	h := Handler(Options{DashboardEnabled: enabled.Load})

	root := httptest.NewRecorder()
	h.ServeHTTP(root, httptest.NewRequest(http.MethodGet, "http://nimbus.local/", nil))
	if root.Code != http.StatusTemporaryRedirect {
		t.Fatalf("enabled root status = %d", root.Code)
	}

	enabled.Store(false)
	root = httptest.NewRecorder()
	h.ServeHTTP(root, httptest.NewRequest(http.MethodGet, "http://nimbus.local/", nil))
	if root.Code != http.StatusOK || !strings.Contains(root.Body.String(), `"mode":"headless"`) {
		t.Fatalf("disabled root response = %d %q", root.Code, root.Body.String())
	}
	dashboard := httptest.NewRecorder()
	h.ServeHTTP(dashboard, httptest.NewRequest(http.MethodGet, "http://nimbus.local/dashboard", nil))
	if dashboard.Code != http.StatusNotFound {
		t.Fatalf("disabled dashboard status = %d", dashboard.Code)
	}
}

func TestNilDashboardEnabledDefaultsToEnabled(t *testing.T) {
	res := httptest.NewRecorder()
	Handler(Options{}).ServeHTTP(res, httptest.NewRequest(http.MethodGet, "http://nimbus.local/", nil))
	if res.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusTemporaryRedirect)
	}
}

func TestSPABuiltRejectsEmptyAndPlaceholderBuilds(t *testing.T) {
	tests := []struct {
		name string
		html string
		want bool
	}{
		{name: "empty", html: "", want: false},
		{name: "placeholder", html: "<!-- nimbus-frontend-placeholder -->", want: false},
		{name: "production", html: "<!doctype html><div id=\"root\"></div>", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fsys := fstest.MapFS{"index.html": {Data: []byte(tt.html)}}
			if got := spaBuilt(fsys); got != tt.want {
				t.Fatalf("spaBuilt() = %v, want %v", got, tt.want)
			}
		})
	}
}
