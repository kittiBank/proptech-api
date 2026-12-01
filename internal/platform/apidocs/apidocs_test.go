package apidocs

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"

	"github.com/kittiBank/proptech-api/api"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
)

func router(enabled bool) http.Handler {
	r := chi.NewRouter()
	r.NotFound(httpx.NotFound)
	Register(r, enabled)
	return r
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestDocs_enabled(t *testing.T) {
	h := router(true)

	rec := get(h, "/docs")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
	body := rec.Body.String()
	assert.Contains(t, body, `<div id="swagger-ui">`)
	assert.Contains(t, body, `src="/docs/swagger-ui-bundle.js"`)
	assert.Contains(t, body, `src="/docs/init.js"`)
	assert.NotContains(t, body, "<script>", "no inline scripts (CSP script-src 'self')")

	csp := rec.Header().Get("Content-Security-Policy")
	assert.Contains(t, csp, "script-src 'self'")
	assert.Contains(t, csp, "frame-ancestors 'none'")
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))

	for path, ctype := range map[string]string{
		"/docs/swagger-ui-bundle.js": "text/javascript; charset=utf-8",
		"/docs/swagger-ui.css":       "text/css; charset=utf-8",
		"/docs/init.js":              "text/javascript; charset=utf-8",
		"/docs/favicon-32x32.png":    "image/png",
	} {
		rec := get(h, path)
		assert.Equal(t, http.StatusOK, rec.Code, path)
		assert.Equal(t, ctype, rec.Header().Get("Content-Type"), path)
	}
	assert.Contains(t, get(h, "/docs/init.js").Body.String(), `"/v1/openapi.yaml"`)
}

func TestSpec_enabled(t *testing.T) {
	rec := get(router(true), "/v1/openapi.yaml")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/yaml; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Equal(t, string(api.OpenAPI), rec.Body.String())
}

func TestDocs_disabledIs404(t *testing.T) {
	h := router(false)
	for _, path := range []string{"/docs", "/docs/init.js", "/docs/swagger-ui-bundle.js", "/v1/openapi.yaml"} {
		rec := get(h, path)
		assert.Equal(t, http.StatusNotFound, rec.Code, path)
		assert.Contains(t, rec.Body.String(), `"not_found"`, path)
	}
}

func TestDocs_unknownAssetIs404(t *testing.T) {
	assert.Equal(t, http.StatusNotFound, get(router(true), "/docs/nope.js").Code)
	assert.Equal(t, http.StatusNotFound, get(router(true), "/docs/../../go.mod").Code)
}
