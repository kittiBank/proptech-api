//go:build integration

package main

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/db/migrations"
	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/outbox"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

// TestWorker_runsAJobFromTheOutbox: a job written to the outbox is relayed, consumed once and
// recorded; /readyz reports all three dependencies; cancel stops the worker cleanly.
func TestWorker_runsAJobFromTheOutbox(t *testing.T) {
	pg := testinfra.StartPostgres(t)
	rmq := testinfra.StartRabbitMQ(t)
	rds := testinfra.StartRedis(t)

	cfg := testConfig()
	cfg.HTTPAddr = freeAddr(t)
	cfg.DB = testinfra.DBConfig(pg.DSN)
	cfg.RabbitMQ.URL = rmq.URL
	cfg.Redis.URL = rds.URL
	cfg.Outbox.RelayInterval = 50 * time.Millisecond

	g, err := db.Open(t.Context(), cfg.DB, "test", discard)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close(g) })
	m, err := db.NewMigrator(g, migrations.FS, discard)
	require.NoError(t, err)
	require.NoError(t, m.Up(t.Context()))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, discard) }()
	t.Cleanup(cancel)

	require.Eventually(t, func() bool {
		resp, err := http.Get("http://" + cfg.HTTPAddr + "/readyz") //nolint:noctx // test
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}, 20*time.Second, 100*time.Millisecond)
	_, body := get(t, "http://"+cfg.HTTPAddr+"/readyz")
	assert.JSONEq(t, `{"status":"ready","checks":{"postgres":"ok","rabbitmq":"ok","redis":"ok"}}`, body)

	w := outbox.NewWriter(g, clock.System())
	require.NoError(t, db.NewTxManager(g).Do(t.Context(), func(ctx context.Context) error {
		return w.Job(ctx, outbox.CleanupOutbox{})
	}))

	assert.Eventually(t, func() bool {
		var n int64
		_ = g.Raw(`SELECT count(*) FROM processed_messages WHERE consumer = 'jobs.outbox.cleanup'`).Scan(&n).Error
		return n == 1
	}, 15*time.Second, 100*time.Millisecond, "job consumed and recorded")
	var unsent int64
	require.NoError(t, g.Raw(`SELECT count(*) FROM outbox WHERE published_at IS NULL`).Scan(&unsent).Error)
	assert.Zero(t, unsent)

	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(20 * time.Second):
		t.Fatal("worker did not stop")
	}
}
