// Package apidocs serves Swagger UI at /docs and the contract at /v1/openapi.yaml (local and staging only).
package apidocs

import (
	"embed"
	"io/fs"
	"net/http"
	"path"

	"github.com/go-chi/chi/v5"

	"github.com/kittiBank/proptech-api/api"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
)

// Swagger UI is vendored by scripts/update_swagger_ui.sh (version in swaggerui/VERSION).
//
//go:embed static swaggerui
var assets embed.FS

// SpecPath is where the contract is served; Swagger UI loads it from here.
const SpecPath = "/v1/openapi.yaml"

// csp allows only same-origin scripts; Swagger UI needs inline styles and data: images.
const csp = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
	"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"

var contentTypes = map[string]string{
	".js":   "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".png":  "image/png",
	".html": "text/html; charset=utf-8",
}

// Register adds /docs, /docs/{file} and /v1/openapi.yaml. When enabled is false they answer 404,
// so production never exposes the docs (config refuses DOCS_ENABLED in production).
func Register(r chi.Router, enabled bool) {
	if !enabled {
		r.Get("/docs", httpx.NotFound)
		r.Get("/docs/*", httpx.NotFound)
		r.Get(SpecPath, httpx.NotFound)
		return
	}
	r.Get("/docs", serveFile("static/index.html"))
	r.Get("/docs/{file}", serveAsset)
	r.Get(SpecPath, serveSpec)
}

// serveSpec writes the embedded api/openapi.yaml.
func serveSpec(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(api.OpenAPI)
}

// serveAsset serves init.js from static/ and the vendored Swagger UI files.
func serveAsset(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "file")
	for _, dir := range []string{"static", "swaggerui"} {
		p := path.Join(dir, name)
		if path.Dir(p) != dir || path.Ext(p) == ".html" { // no traversal; index only via /docs
			continue
		}
		if _, err := fs.Stat(assets, p); err == nil {
			serveFile(p)(w, r)
			return
		}
	}
	httpx.NotFound(w, r)
}

// serveFile writes one embedded file with security headers.
func serveFile(p string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := assets.ReadFile(p)
		if err != nil {
			httpx.NotFound(w, r)
			return
		}
		h := w.Header()
		if ct, ok := contentTypes[path.Ext(p)]; ok {
			h.Set("Content-Type", ct)
		}
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-cache")
		_, _ = w.Write(b)
	}
}
