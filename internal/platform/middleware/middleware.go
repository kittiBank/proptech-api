// Package middleware holds the HTTP middleware chain. Order is set in cmd/api (CODE_RULES.md §8).
package middleware

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"regexp"
	"runtime/debug"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/kittiBank/proptech-api/internal/integrations"
	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
)

// RequestIDHeader carries the request id in both directions.
const RequestIDHeader = "X-Request-Id"

// safeRequestID limits incoming ids to short, log- and header-safe strings.
var safeRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// RequestID keeps a safe incoming X-Request-Id or generates "req_<16 hex>", stores it in ctx and echoes it.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(RequestIDHeader)
		if !safeRequestID.MatchString(id) {
			id = newRequestID()
		}
		w.Header().Set(RequestIDHeader, id)
		next.ServeHTTP(w, r.WithContext(httpx.WithRequestID(r.Context(), id)))
	})
}

func newRequestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error
	return "req_" + hex.EncodeToString(b)
}

// MockTracking lets mock adapters flag the request (integrations.MarkMock), so httpx sets meta.mock.
func MockTracking(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(integrations.WithMockTracking(r.Context())))
	})
}

// Logger puts a request-scoped logger (with request_id) in ctx and logs one line per request.
// Query strings are never logged (they can hold tokens or emails). 5xx log at ERROR, except 501
// (a contract operation not built yet);
// quietPaths (probes) log at DEBUG unless they fail.
func Logger(base *slog.Logger, quietPaths ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			l := base.With("request_id", httpx.RequestID(r.Context()))
			ww := chimw.NewWrapResponseWriter(w, r.ProtoMajor)

			next.ServeHTTP(ww, r.WithContext(logger.WithLogger(r.Context(), l)))

			status := ww.Status()
			if status == 0 { // handler wrote nothing
				status = http.StatusOK
			}
			level := slog.LevelInfo
			switch {
			case status >= http.StatusInternalServerError && status != http.StatusNotImplemented:
				level = slog.LevelError
			case slices.Contains(quietPaths, r.URL.Path):
				level = slog.LevelDebug
			}
			route := ""
			if rc := chi.RouteContext(r.Context()); rc != nil {
				route = rc.RoutePattern()
			}
			l.LogAttrs(r.Context(), level, "request done",
				slog.String("method", r.Method),
				slog.String("route", route),
				slog.String("path", r.URL.Path),
				slog.Int("status", status),
				slog.Int("bytes", ww.BytesWritten()),
				slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
			)
		})
	}
}

// statusWriter is implemented by the Logger's response wrapper.
type statusWriter interface{ Status() int }

// Recover turns a panic into a logged 500 envelope. It is a safety net: code returns errors, not panics.
// Put it inside Logger so the access log records the 500.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if rec == http.ErrAbortHandler { //nolint:errorlint // sentinel panic value, compared as net/http does
				panic(rec)
			}
			logger.From(r.Context()).ErrorContext(r.Context(), "panic recovered",
				"panic", rec, "stack", string(debug.Stack()))
			if sw, ok := w.(statusWriter); ok && sw.Status() != 0 {
				return // headers already sent; nothing more we can do
			}
			httpx.Error(w, r, apperr.Internal(nil))
		}()
		next.ServeHTTP(w, r)
	})
}

// RouteLimit is a body limit for one route; Path is the exact request path.
type RouteLimit struct {
	Method, Path string
	MaxBytes     int64
}

// BodyLimit rejects bodies over maxBytes, or over the limit of a matching route: 413 up front when Content-Length says so,
// otherwise reads fail with *http.MaxBytesError (httpx.Decode maps it to 413).
func BodyLimit(maxBytes int64, routes ...RouteLimit) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			limit := maxBytes
			for _, rl := range routes {
				if r.Method == rl.Method && r.URL.Path == rl.Path {
					limit = rl.MaxBytes
				}
			}
			if r.ContentLength > limit {
				httpx.Error(w, r, apperr.PayloadTooLarge())
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			next.ServeHTTP(w, r)
		})
	}
}
