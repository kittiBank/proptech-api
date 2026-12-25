package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/config"
	"github.com/kittiBank/proptech-api/internal/platform/health"
)

var discard = slog.New(slog.DiscardHandler)

func testConfig() config.Worker {
	return config.Worker{
		AppEnv:           config.EnvLocal,
		HTTPAddr:         "127.0.0.1:0",
		ShutdownTimeout:  time.Second,
		ReadinessTimeout: time.Second,
		DB: config.DB{
			URL:             "postgres://u:s3cret@127.0.0.1:1/db?connect_timeout=1",
			MaxOpenConns:    2,
			MaxIdleConns:    1,
			ConnMaxLifetime: time.Minute,
			ConnMaxIdleTime: time.Minute,
			SlowQuery:       time.Second,
		},
		RabbitMQ: config.RabbitMQ{URL: "amqp://u:s3cret@127.0.0.1:1/", Prefetch: 1, HandlerTimeout: time.Second,
			RetryDelays: []time.Duration{time.Second}},
		Redis:             config.Redis{URL: "redis://:s3cret@127.0.0.1:1/0"},
		Outbox:            config.Outbox{RelayInterval: time.Second, BatchSize: 10, RetentionDays: 7, CleanupCron: "0 3 * * *"},
		ProcessedMessages: config.ProcessedMessages{RetentionDays: 30, CleanupCron: "30 3 * * *"},
		Scheduler:         config.Scheduler{Timezone: "UTC", Location: time.UTC, LockTTL: time.Second},
		SMTP: config.SMTP{Host: "127.0.0.1", Port: 1025, From: "PropertyHub <no-reply@propertyhub.local>",
			TLS: "none", Timeout: time.Second},
		Storage: config.Storage{
			Endpoint: "127.0.0.1:1", PublicURL: "http://localhost:9000", AccessKey: "a", SecretKey: "storage-s3cret", Region: "us-east-1",
			Buckets: config.Buckets{ListingPhotos: "p", KYC: "k", Invoices: "i", Exports: "e", Chat: "c"},
		},
		Account: config.Account{ExportLinkTTL: time.Hour, DeleteGraceDays: 30, DeleteSweepCron: "0 4 * * *"},
	}
}

func TestRun_badSMTPConfigFailsFast(t *testing.T) {
	cfg := testConfig()
	cfg.SMTP.TLS = "ssl"
	cfg.SMTP.Username, cfg.SMTP.Password = "u", "smtp-s3cret"
	err := run(t.Context(), cfg, slog.New(slog.DiscardHandler))
	require.Error(t, err)
	assert.ErrorContains(t, err, "SMTP_TLS")
	assert.NotContains(t, err.Error(), "smtp-s3cret")
}

func TestRun_databaseUnreachableFailsFast(t *testing.T) {
	err := run(t.Context(), testConfig(), discard)
	require.Error(t, err)
	assert.ErrorContains(t, err, "database")
	assert.NotContains(t, err.Error(), "s3cret")
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	return addr
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url) //nolint:noctx // test helper
	require.NoError(t, err)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func TestServeHealth(t *testing.T) {
	cfg := testConfig()
	cfg.HTTPAddr = freeAddr(t)
	failing := health.CheckFunc("rabbitmq", func(context.Context) error { return errors.New("down") })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveHealth(ctx, cfg, discard, failing) }()

	require.Eventually(t, func() bool {
		_, err := http.Get("http://" + cfg.HTTPAddr + "/healthz") //nolint:noctx // test
		return err == nil
	}, 2*time.Second, 20*time.Millisecond)
	code, body := get(t, "http://"+cfg.HTTPAddr+"/healthz")
	assert.Equal(t, http.StatusOK, code)
	assert.JSONEq(t, `{"status":"ok"}`, body)
	code, body = get(t, "http://"+cfg.HTTPAddr+"/readyz")
	assert.Equal(t, http.StatusServiceUnavailable, code)
	assert.Contains(t, body, `"rabbitmq":"fail"`)
	code, _ = get(t, "http://"+cfg.HTTPAddr+"/other")
	assert.Equal(t, http.StatusNotFound, code)

	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("health server did not stop")
	}
}

// A client connection that never sent a request (a browser or http.Transport pre-dial) counts as busy
// for 5 s in http.Server.Shutdown; it must not turn a clean stop into an error.
func TestServeHealth_stopsWithAnUnusedConnection(t *testing.T) {
	cfg := testConfig()
	cfg.HTTPAddr = freeAddr(t)
	cfg.ShutdownTimeout = 200 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serveHealth(ctx, cfg, discard) }()

	var conn net.Conn
	require.Eventually(t, func() bool {
		var err error
		conn, err = net.Dial("tcp", cfg.HTTPAddr) //nolint:noctx // test
		return err == nil
	}, 2*time.Second, 20*time.Millisecond)
	defer func() { _ = conn.Close() }()
	// Answered after conn was accepted, so the server knows about conn before it stops.
	code, _ := get(t, "http://"+cfg.HTTPAddr+"/healthz")
	require.Equal(t, http.StatusOK, code)

	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("health server did not stop")
	}
}

func TestSchedule_registersCleanupJobs(t *testing.T) {
	s, err := newScheduler(testConfig(), nil, nil, discard)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Shutdown() })

	cfg := testConfig()
	cfg.Outbox.CleanupCron = "not a cron"
	_, err = newScheduler(cfg, nil, nil, discard)
	assert.ErrorContains(t, err, "outbox.cleanup")
}

func TestHealthcheck(t *testing.T) {
	cfg := testConfig()
	cfg.HTTPAddr = freeAddr(t)
	_, port, err := net.SplitHostPort(cfg.HTTPAddr)
	require.NoError(t, err)

	assert.Error(t, healthcheck(t.Context(), ":"+port), "nothing listening")
	assert.Error(t, healthcheck(t.Context(), "nonsense"))

	var down atomic.Bool
	check := health.CheckFunc("postgres", func(context.Context) error {
		if !down.Load() {
			return nil
		}
		return errors.New("down")
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = serveHealth(ctx, cfg, discard, check) }()
	require.Eventually(t, func() bool { return healthcheck(t.Context(), ":"+port) == nil }, 2*time.Second, 20*time.Millisecond)
	down.Store(true)
	assert.ErrorContains(t, healthcheck(t.Context(), ":"+port), "503")
}
