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

	"github.com/kittiBank/proptech-api/internal/integrations/devoutbox"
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
		Redis:       config.Redis{URL: "redis://:p@127.0.0.1:1/0"},
		Storage: config.Storage{
			Endpoint: "127.0.0.1:1", PublicURL: "http://localhost:9000", AccessKey: "a", SecretKey: "storage-secret",
			Region: "us-east-1", UploadURLTTL: time.Minute, DownloadURLTTL: time.Minute,
			Buckets: config.Buckets{ListingPhotos: "p", KYC: "k", Invoices: "i", Exports: "e", Chat: "c"},
		},
		Encryption: config.Encryption{Keys: "k1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", ActiveKey: "k1"},
		Dev:        config.Dev{EndpointsEnabled: true, OutboxMax: 10, OutboxTTL: time.Hour},
		Integrations: config.Integrations{
			Google: "mock", LINELogin: "mock", Payment: "mock", SMS: "mock", LINEMessaging: "mock",
			Geocoding: "mock", KYC: "mock", Vision: "mock", Calendar: "mock", Captcha: "mock",
		},
	}
}

type fakeOutbox struct{}

func (fakeOutbox) List(context.Context) ([]devoutbox.Entry, error) {
	return []devoutbox.Entry{{Channel: devoutbox.SMS, To: "081", Body: "OTP 1", SentAt: time.Unix(0, 0).UTC()}}, nil
}

func mustRouter(t *testing.T) http.Handler {
	t.Helper()
	r, err := newRouter(t.Context(), testConfig(":0"), slog.New(slog.DiscardHandler), deps{devOutbox: fakeOutbox{}})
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
	off, err := newRouter(t.Context(), cfg, slog.New(slog.DiscardHandler), deps{})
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
	_, err := newRouter(t.Context(), cfg, slog.New(slog.DiscardHandler), deps{})
	assert.Error(t, err)
}

func TestServe_servesAndShutsDown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, testConfig(addr), slog.New(slog.DiscardHandler), deps{}) }()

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

	err = serve(context.Background(), testConfig(ln.Addr().String()), slog.New(slog.DiscardHandler), deps{})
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
	r, err := newRouter(t.Context(), testConfig(":0"), slog.New(slog.DiscardHandler), deps{checks: []health.Checker{failing}})
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Contains(t, rec.Body.String(), `"postgres":"fail"`)
}

func TestRouter_devRoutes(t *testing.T) {
	rec := httptest.NewRecorder()
	mustRouter(t).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/dev/outbox", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"mock":true`)
	assert.Contains(t, rec.Body.String(), `"body":"OTP 1"`)

	rec = httptest.NewRecorder()
	mustRouter(t).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/dev/payments/01JABC/complete", nil))
	assert.Equal(t, http.StatusNotImplemented, rec.Code, "enabled but not built yet")

	cfg := testConfig(":0")
	cfg.Dev.EndpointsEnabled = false
	off, err := newRouter(t.Context(), cfg, slog.New(slog.DiscardHandler), deps{})
	require.NoError(t, err)
	for _, path := range []string{"/v1/dev/outbox", "/v1/dev/oauth/google"} {
		rec := httptest.NewRecorder()
		off.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, http.StatusNotFound, rec.Code, "%s: disabled dev routes are 404, not 501", path)
	}
}

func TestRun_badEncryptionKeysFailFast(t *testing.T) {
	cfg := testConfig("127.0.0.1:0")
	cfg.Encryption.Keys = "k1:c2hvcnQ="
	err := run(t.Context(), cfg, slog.New(slog.DiscardHandler))
	require.Error(t, err)
	assert.ErrorContains(t, err, "encryption keys")
	assert.NotContains(t, err.Error(), "c2hvcnQ")
}

func TestRun_badStorageConfigFailsFast(t *testing.T) {
	cfg := testConfig("127.0.0.1:0")
	cfg.Storage.PublicURL = "localhost:9000"
	err := run(t.Context(), cfg, slog.New(slog.DiscardHandler))
	require.Error(t, err)
	assert.ErrorContains(t, err, "storage")
	assert.NotContains(t, err.Error(), "storage-secret")
}
