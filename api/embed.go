// Package api embeds the OpenAPI contract so the binary can serve and enforce it.
package api

import _ "embed"

// OpenAPI is api/openapi.yaml, the API contract (OpenAPI 3.1).
//
//go:embed openapi.yaml
var OpenAPI []byte
