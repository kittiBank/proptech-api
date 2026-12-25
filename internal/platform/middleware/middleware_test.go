package middleware

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/integrations"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
)

var okHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
})

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
		Meta struct {
			RequestID string `json:"requestId"`
		} `json:"meta"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
	return body.Error.Code
}

// ── RequestID ──────────────────────────────────────────────────────────────

func TestRequestID_generates(t *testing.T) {
	var seen string
	h := RequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = httpx.RequestID(r.Context())
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	assert.Regexp(t, regexp.MustCompile(`^req_[0-9a-f]{16}$`), seen)
	assert.Equal(t, seen, rec.Header().Get("X-Request-Id"))
}

func TestRequestID_keepsValidIncoming(t *testing.T) {
	var seen string
	h := RequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = httpx.RequestID(r.Context())
	}))
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-Request-Id", "web-7f3a_01.b")
	h.ServeHTTP(httptest.NewRecorder(), r)
	assert.Equal(t, "web-7f3a_01.b", seen)
}

func TestRequestID_replacesUnsafeIncoming(t *testing.T) {
	for _, bad := range []string{"has space", "evil\nX-Injected: 1", "<script>", strings.Repeat("a", 65)} {
		var seen string
		h := RequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			seen = httpx.RequestID(r.Context())
		}))
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("X-Request-Id", bad)
		h.ServeHTTP(httptest.NewRecorder(), r)
		assert.True(t, strings.HasPrefix(seen, "req_"), "bad id %q should be replaced, got %q", bad, seen)
	}
}

// ── MockTracking ───────────────────────────────────────────────────────────

func TestMockTracking(t *testing.T) {
	h := MockTracking(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		integrations.MarkMock(r.Context())
		httpx.OK(w, r, nil)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, "true", rec.Header().Get("X-Mock"))
}

// ── Logger ─────────────────────────────────────────────────────────────────

func TestLogger(t *testing.T) {
	var logs bytes.Buffer
	l := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	r := chi.NewRouter()
	r.Use(RequestID, Logger(l))
	r.Get("/v1/listings/{slug}", func(w http.ResponseWriter, r *http.Request) {
		logger.From(r.Context()).Info("inside handler")
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("hello"))
	})

	req := httptest.NewRequest(http.MethodGet, "/v1/listings/condo-1?email=a@b.co&token=secret", nil)
	r.ServeHTTP(httptest.NewRecorder(), req)

	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	require.Len(t, lines, 2)
	var inside, done map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &inside))
	require.NoError(t, json.Unmarshal([]byte(lines[1]), &done))

	assert.NotEmpty(t, inside["request_id"], "handler logs carry request_id")
	assert.Equal(t, inside["request_id"], done["request_id"])
	assert.Equal(t, "request done", done["msg"])
	assert.Equal(t, "GET", done["method"])
	assert.Equal(t, "/v1/listings/{slug}", done["route"])
	assert.Equal(t, "/v1/listings/condo-1", done["path"])
	assert.EqualValues(t, http.StatusTeapot, done["status"])
	assert.EqualValues(t, 5, done["bytes"])
	assert.Contains(t, done, "duration_ms")
	assert.NotContains(t, logs.String(), "secret", "query strings are never logged")
	assert.NotContains(t, logs.String(), "a@b.co")
}

func TestLogger_levels(t *testing.T) {
	tests := []struct {
		path   string
		status int
		level  string
	}{
		{"/v1/x", 200, "INFO"},
		{"/v1/x", 404, "INFO"},
		{"/v1/x", 500, "ERROR"},
		{"/v1/x", 501, "INFO"},
		{"/healthz", 200, "DEBUG"},
		{"/readyz", 503, "ERROR"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			var logs bytes.Buffer
			l := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			h := Logger(l, "/healthz", "/readyz")(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
			}))
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, tt.path, nil))
			assert.Contains(t, logs.String(), `"level":"`+tt.level+`"`)
		})
	}
}

// ── Recover ────────────────────────────────────────────────────────────────

func TestRecover(t *testing.T) {
	var logs bytes.Buffer
	l := slog.New(slog.NewJSONHandler(&logs, nil))

	h := RequestID(Logger(l)(Recover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("nil map write")
	}))))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/x", nil))

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, "internal", errorCode(t, rec))
	assert.NotContains(t, rec.Body.String(), "nil map write")
	assert.Contains(t, logs.String(), "nil map write")
	assert.Contains(t, logs.String(), "stack")
	assert.Contains(t, logs.String(), `"status":500`, "access log sees the 500")
}

func TestRecover_afterHeadersWritten(t *testing.T) {
	h := Logger(slog.New(slog.DiscardHandler))(Recover(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`partial`))
		panic("late")
	})))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "partial", rec.Body.String(), "no second body appended")
}

func TestRecover_abortHandlerPropagates(t *testing.T) {
	h := Recover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	})
}

// ── CORS ───────────────────────────────────────────────────────────────────

func newCORS(t *testing.T) func(http.Handler) http.Handler {
	t.Helper()
	mw, err := CORS(CORSOptions{
		AllowedOrigins: []string{"http://localhost:3000", "http://admin.localhost:3000"},
		MaxAge:         10 * time.Minute,
	})
	require.NoError(t, err)
	return mw
}

func TestCORS_simpleRequestAllowed(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/v1/x", nil)
	r.Header.Set("Origin", "http://admin.localhost:3000")
	rec := httptest.NewRecorder()
	newCORS(t)(okHandler).ServeHTTP(rec, r)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "http://admin.localhost:3000", rec.Header().Get("Access-Control-Allow-Origin"))
	assert.Equal(t, "true", rec.Header().Get("Access-Control-Allow-Credentials"))
	assert.Contains(t, rec.Header().Get("Access-Control-Expose-Headers"), "X-Request-Id")
	assert.Contains(t, rec.Header().Get("Access-Control-Expose-Headers"), "X-Mock")
	assert.Contains(t, rec.Header().Get("Access-Control-Expose-Headers"), "X-CSRF-Token", "the FE reads the token from responses")
	assert.Contains(t, rec.Header().Values("Vary"), "Origin")
}

func TestCORS_preflight(t *testing.T) {
	r := httptest.NewRequest(http.MethodOptions, "/v1/x", nil)
	r.Header.Set("Origin", "http://localhost:3000")
	r.Header.Set("Access-Control-Request-Method", "PATCH")
	r.Header.Set("Access-Control-Request-Headers", "content-type")
	rec := httptest.NewRecorder()
	called := false
	newCORS(t)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })).ServeHTTP(rec, r)

	assert.False(t, called, "preflight is answered by the middleware")
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, "http://localhost:3000", rec.Header().Get("Access-Control-Allow-Origin"))
	assert.Contains(t, rec.Header().Get("Access-Control-Allow-Methods"), "PATCH")
	assert.Contains(t, rec.Header().Get("Access-Control-Allow-Headers"), "Content-Type")
	assert.Equal(t, "600", rec.Header().Get("Access-Control-Max-Age"))
}

func TestCORS_disallowedOrigin(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/v1/x", nil)
	r.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	newCORS(t)(okHandler).ServeHTTP(rec, r)

	assert.Equal(t, http.StatusOK, rec.Code, "server still answers; the browser blocks the read")
	assert.Empty(t, rec.Header().Get("Access-Control-Allow-Origin"))

	r = httptest.NewRequest(http.MethodOptions, "/v1/x", nil)
	r.Header.Set("Origin", "https://evil.example")
	r.Header.Set("Access-Control-Request-Method", "POST")
	rec = httptest.NewRecorder()
	newCORS(t)(okHandler).ServeHTTP(rec, r)
	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Empty(t, rec.Header().Get("Access-Control-Allow-Origin"))
}

func TestCORS_invalidOptions(t *testing.T) {
	for _, origins := range [][]string{
		nil,
		{"*"},
		{"localhost:3000"},
		{"http://localhost:3000/"},
		{"http://localhost:3000/app"},
	} {
		_, err := CORS(CORSOptions{AllowedOrigins: origins, MaxAge: time.Minute})
		assert.Error(t, err, "%v", origins)
	}
}

// ── BodyLimit ──────────────────────────────────────────────────────────────

func TestBodyLimit_contentLengthTooLarge(t *testing.T) {
	called := false
	h := BodyLimit(10)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("a", 11))))

	assert.False(t, called)
	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	assert.Equal(t, "payload_too_large", errorCode(t, rec))
}

func TestBodyLimit_streamedBodyCapped(t *testing.T) {
	var readErr error
	h := BodyLimit(10)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, readErr = io.ReadAll(r.Body)
	}))
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("a", 11)))
	r.ContentLength = -1 // chunked: size unknown up front
	h.ServeHTTP(httptest.NewRecorder(), r)

	var maxErr *http.MaxBytesError
	assert.ErrorAs(t, readErr, &maxErr)
}

func TestBodyLimit_underLimit(t *testing.T) {
	var body []byte
	h := BodyLimit(10)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader("small")))
	assert.Equal(t, "small", string(body))
}

func TestBodyLimit_routeOverride(t *testing.T) {
	h := BodyLimit(10, RouteLimit{Method: http.MethodPatch, Path: "/v1/me/profile", MaxBytes: 20})(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	for _, tc := range []struct {
		method, path string
		size, want   int
	}{
		{http.MethodPatch, "/v1/me/profile", 15, http.StatusOK},
		{http.MethodPatch, "/v1/me/profile", 21, http.StatusRequestEntityTooLarge},
		{http.MethodPost, "/v1/me/profile", 15, http.StatusRequestEntityTooLarge},
		{http.MethodPatch, "/v1/me/other", 15, http.StatusRequestEntityTooLarge},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(strings.Repeat("a", tc.size))))
		assert.Equal(t, tc.want, rec.Code, "%s %s %d", tc.method, tc.path, tc.size)
	}
}
