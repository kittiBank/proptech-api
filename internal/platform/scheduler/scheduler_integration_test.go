//go:build integration

package scheduler_test

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/redisx"
	"github.com/kittiBank/proptech-api/internal/platform/scheduler"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

func TestRedisLocker_oneInstancePerRun(t *testing.T) {
	r := testinfra.StartRedis(t)
	rdb, err := redisx.Open(t.Context(), r.URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = rdb.Close() })
	require.NoError(t, redisx.HealthCheck(rdb).Check(t.Context()))

	a := scheduler.NewRedisLocker(rdb, 500*time.Millisecond)
	b := scheduler.NewRedisLocker(rdb, 500*time.Millisecond)

	lock, err := a.Lock(t.Context(), "outbox.cleanup")
	require.NoError(t, err)
	require.NoError(t, lock.Unlock(t.Context()))

	_, err = b.Lock(t.Context(), "outbox.cleanup")
	assert.ErrorIs(t, err, scheduler.ErrLocked, "unlock keeps the key until the TTL")
	_, err = b.Lock(t.Context(), "saved_search.digest")
	assert.NoError(t, err, "other jobs are independent")

	time.Sleep(600 * time.Millisecond)
	_, err = b.Lock(t.Context(), "outbox.cleanup")
	assert.NoError(t, err, "next run after the TTL")
}

// TestScheduler_twoInstancesFireOnce runs two schedulers on the same every-second job (6-field spec):
// each tick runs on exactly one of them.
func TestScheduler_twoInstancesFireOnce(t *testing.T) {
	r := testinfra.StartRedis(t)
	rdb, err := redisx.Open(t.Context(), r.URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = rdb.Close() })

	var runs atomic.Int32
	var mu sync.Mutex
	ticks := map[int64]int{}
	startInstance := func() {
		s, err := scheduler.New(time.UTC, scheduler.NewRedisLocker(rdb, 700*time.Millisecond), slog.New(slog.DiscardHandler))
		require.NoError(t, err)
		require.NoError(t, s.Add("test.tick", "* * * * * *", func(context.Context) error {
			runs.Add(1)
			mu.Lock()
			ticks[time.Now().Unix()]++
			mu.Unlock()
			return nil
		}))
		s.Start()
		t.Cleanup(func() { _ = s.Shutdown() })
	}
	startInstance()
	startInstance()

	time.Sleep(3500 * time.Millisecond)
	assert.GreaterOrEqual(t, runs.Load(), int32(2))
	mu.Lock()
	defer mu.Unlock()
	for sec, n := range ticks {
		assert.Equal(t, 1, n, "tick %d ran on both instances", sec)
	}
}
