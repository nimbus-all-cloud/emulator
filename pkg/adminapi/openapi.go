package adminapi

import (
	_ "embed"
	"net/http"

	"github.com/nimbus-all-cloud/emulator/api"
)

// OpenAPIYAML aliases the single canonical document owned by package api.
// Keep the alias for callers that historically read adminapi.OpenAPIYAML.
var OpenAPIYAML = api.OpenAPIYAML

// OpenAPIHandler serves GET /openapi.yaml at the root level.
func OpenAPIHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(OpenAPIYAML)
}

//go:embed swagger.html
var swaggerHTML []byte

// SwaggerHandler serves GET /swagger: a fully self-contained,
// dependency-free endpoint browser that fetches /openapi.yaml (SPEC §2 —
// no CDN, works offline).
func SwaggerHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(swaggerHTML)
}
