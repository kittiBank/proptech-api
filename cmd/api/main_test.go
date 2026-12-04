package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/config"
	"github.com/kittiBank/proptech-api/internal/platform/health"
)

func testConfig(addr string) config.Config {
	return config.Config{
		AppEnv: config.EnvLocal,
		HTTP: config.HTTP{
			Addr:              addr,
			ReadHeaderTimeout: time.Second,
			ReadTimeout:       time.Second,
			WriteTimeout:      time.Second,
			IdleTimeout:       time.Second,
			ShutdownTimeout:   time.Second,
			MaxBodyBytes:      1 << 20,
		},
		ReadinessTimeout: time.Second,
		CORS: config.CORS{
			AllowedOrigins: []string{"http://localhost:3000"},
			MaxAge:         time.Minute,
		},
		DB: config.DB{
			MaxOpenConns:    2,
			MaxIdleConns:    1,
			ConnMaxLifetime: time.Minute,
			ConnMaxIdleTime: time.Minute,
			SlowQuery:       time.Second,
		},
		DocsEnabled: true,
	}
}

func mustRouter(t *testing.T) http.Handler {
	t.Helper()
	r, err := newRouter(t.Context(), testConfig(":0"), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	return r
}

func TestRouter_healthRoutesArePlain(t *testing.T) {
	r := mustRouter(t)
	for _, path := range []string{"/healthz", "/readyz"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusOK, rec.Code, path)
		assert.NotContains(t, rec.Body.String(), "success", "probes are not wrapped in the envelope")
		assert.NotEmpty(t, rec.Header().Get("X-Request-Id"))
	}
}

func TestRouter_unknownRouteIsEnvelope404(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/nope", nil)
	req.Header.Set("X-Request-Id", "req_fromweb")
	mustRouter(t).ServeHTTP(rec, req)

	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "req_fromweb", rec.Header().Get("X-Request-Id"))
	assert.JSONEq(t, `{"success":false,"data":null,
		"error":{"code":"not_found","message":"ไม่พบข้อมูล"},
		"meta":{"requestId":"req_fromweb","mock":false}}`, rec.Body.String())
}

func TestRouter_contractOperationsAre501(t *testing.T) {
	r := mustRouter(t)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/v1/properties"},
		{http.MethodPost, "/v1/auth/login"},
		{http.MethodGet, "/v1/admin/moderation/01JABC"},
		{http.MethodGet, "/metrics"},
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		assert.Equal(t, http.StatusNotImplemented, rec.Code, tc.path)
		assert.Contains(t, rec.Body.String(), `"not_implemented"`, tc.path)
	}
}

func TestRouter_docs(t *testing.T) {
	r := mustRouter(t)
	for _, path := range []string{"/docs", "/docs/init.js", "/v1/openapi.yaml"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusOK, rec.Code, path)
	}

	cfg := testConfig(":0")
	cfg.DocsEnabled = false
	off, err := newRouter(t.Context(), cfg, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	for _, path := range []string{"/docs", "/v1/openapi.yaml"} {
		rec := httptest.NewRecorder()
		off.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusNotFound, rec.Code, "%s: disabled docs are 404, not 501", path)
	}
}

func TestRouter_wrongMethodIsEnvelope405(t *testing.T) {
	rec := httptest.NewRecorder()
	mustRouter(t).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/healthz", nil))
	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
	assert.Contains(t, rec.Body.String(), `"method_not_allowed"`)
}

func TestRouter_corsPreflight(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodOptions, "/v1/anything", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	req.Header.Set("Access-Control-Request-Method", "POST")
	mustRouter(t).ServeHTTP(rec, req)

	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, "http://localhost:3000", rec.Header().Get("Access-Control-Allow-Origin"))
}

func TestRouter_invalidCORSConfigFails(t *testing.T) {
	cfg := testConfig(":0")
	cfg.CORS.AllowedOrigins = []string{"*"}
	_, err := newRouter(t.Context(), cfg, slog.New(slog.DiscardHandler))
	assert.Error(t, err)
}

func TestServe_servesAndShutsDown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, testConfig(addr), slog.New(slog.DiscardHandler)) }()

	var resp *http.Response
	require.Eventually(t, func() bool {
		resp, err = http.Get("http://" + addr + "/healthz")
		return err == nil
	}, 2*time.Second, 20*time.Millisecond)
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.JSONEq(t, `{"status":"ok"}`, string(body))

	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("server did not shut down")
	}
}

func TestServe_listenError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()

	err = serve(context.Background(), testConfig(ln.Addr().String()), slog.New(slog.DiscardHandler))
	assert.Error(t, err, "port already in use")
}

func TestRun_databaseUnreachableFailsFast(t *testing.T) {
	cfg := testConfig("127.0.0.1:0")
	cfg.DB.URL = "postgres://u:s3cret@127.0.0.1:1/db?connect_timeout=1"

	err := run(t.Context(), cfg, slog.New(slog.DiscardHandler))
	require.Error(t, err)
	assert.ErrorContains(t, err, "database")
	assert.NotContains(t, err.Error(), "s3cret")
}

func TestRouter_readinessRunsChecks(t *testing.T) {
	failing := health.CheckFunc("postgres", func(context.Context) error { return errors.New("down") })
	r, err := newRouter(t.Context(), testConfig(":0"), slog.New(slog.DiscardHandler), failing)
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Contains(t, rec.Body.String(), `"postgres":"fail"`)
}
