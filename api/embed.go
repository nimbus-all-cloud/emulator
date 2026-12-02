// Package api owns the canonical Nimbus OpenAPI document.
package api

import _ "embed"

// OpenAPIYAML is the API contract served by the emulator and included in
// release bundles.
//
//go:embed openapi.yaml
var OpenAPIYAML []byte
