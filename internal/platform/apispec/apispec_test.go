package apispec

import (
	"bufio"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/httpx"
	"github.com/kittiBank/proptech-api/internal/platform/middleware"
)

func load(t *testing.T) *Spec {
	t.Helper()
	s, err := Load(t.Context())
	require.NoError(t, err)
	return s
}

func TestLoad_specIsValid(t *testing.T) {
	s := load(t)
	assert.Equal(t, "3.1.0", s.Doc.OpenAPI)
	assert.GreaterOrEqual(t, len(s.Operations()), 150)
}

func TestOperations_complete(t *testing.T) {
	ids := map[string]bool{}
	for _, op := range load(t).Operations() {
		assert.NotEmpty(t, op.ID, "%s %s", op.Method, op.Path)
		assert.False(t, ids[op.ID], "duplicate operationId %s", op.ID)
		ids[op.ID] = true
		assert.NotEmpty(t, op.Op.Summary, op.ID)
		assert.NotEmpty(t, op.Op.Tags, op.ID)
		assert.True(t, strings.HasPrefix(op.Path, "/"), op.ID)
	}
}

func TestOperations_fullPaths(t *testing.T) {
	paths := map[string]string{}
	for _, op := range load(t).Operations() {
		paths[op.ID] = op.Path
	}
	assert.Equal(t, "/v1/properties", paths["listProperties"])
	assert.Equal(t, "/v1/me/favorites/{propertyId}", paths["saveFavorite"])
	assert.Equal(t, "/healthz", paths["healthz"], "system routes override servers to /")
	assert.Equal(t, "/docs", paths["swaggerUI"])
	assert.Equal(t, "/v1/openapi.yaml", paths["openapiSpec"])
}

// apiSpecRow matches an endpoint row in docs/API_SPEC.md: | status | METHOD | `/path` | …
var apiSpecRow = regexp.MustCompile("^\\| [^|]+ \\| (GET|POST|PUT|PATCH|DELETE) \\| `([^`]+)` \\|")

// TestSpec_matchesAPISpec keeps docs/API_SPEC.md and api/openapi.yaml listing the same endpoints.
func TestSpec_matchesAPISpec(t *testing.T) {
	f, err := os.Open("../../../docs/API_SPEC.md")
	require.NoError(t, err)
	defer f.Close()

	norm := regexp.MustCompile(`:(\w+)`)
	doc := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if m := apiSpecRow.FindStringSubmatch(sc.Text()); m != nil {
			doc[m[1]+" "+norm.ReplaceAllString(m[2], "{$1}")] = true
		}
	}
	require.NoError(t, sc.Err())

	spec := map[string]bool{}
	for _, op := range load(t).Operations() {
		spec[op.Method+" "+op.SpecPath] = true
	}
	assert.Empty(t, diff(doc, spec), "in API_SPEC.md but not in openapi.yaml")
	assert.Empty(t, diff(spec, doc), "in openapi.yaml but not in API_SPEC.md")
}

func diff(a, b map[string]bool) []string {
	var out []string
	for k := range a {
		if !b[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func newRouter(t *testing.T) http.Handler {
	t.Helper()
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.NotFound(httpx.NotFound)
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("real")) })
	r.Post("/v1/me/drafts", func(w http.ResponseWriter, r *http.Request) { httpx.Created(w, r, nil) })

	n := load(t).RegisterUnimplemented(r, slog.New(slog.DiscardHandler))
	assert.Equal(t, len(load(t).Operations())-2, n, "every operation except the two built ones")
	return r
}

func TestRegisterUnimplemented(t *testing.T) {
	r := newRouter(t)
	tests := []struct {
		method, path string
		status       int
		code         string
	}{
		{http.MethodGet, "/v1/properties", http.StatusNotImplemented, "not_implemented"},
		{http.MethodPatch, "/v1/me/drafts/abc", http.StatusNotImplemented, "not_implemented"},
		{http.MethodPost, "/v1/me/listings/bulk", http.StatusNotImplemented, "not_implemented"},
		{http.MethodPost, "/v1/admin/moderation/approve", http.StatusNotImplemented, "not_implemented"},
		{http.MethodGet, "/v1/admin/moderation/xyz", http.StatusNotImplemented, "not_implemented"},
		{http.MethodPost, "/v1/me/drafts", http.StatusCreated, ""},
		{http.MethodGet, "/v1/does-not-exist", http.StatusNotFound, "not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			assert.Equal(t, tt.status, rec.Code)
			if tt.code != "" {
				var body struct {
					Error struct{ Code string } `json:"error"`
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
				assert.Equal(t, tt.code, body.Error.Code)
			}
		})
	}

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	assert.Equal(t, "real", rec.Body.String(), "built routes are never replaced")
}
