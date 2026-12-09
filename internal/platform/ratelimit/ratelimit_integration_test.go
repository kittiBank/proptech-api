//go:build integration

package ratelimit_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/ratelimit"
	"github.com/kittiBank/proptech-api/internal/platform/redisx"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

func TestLimiter_fixedWindow(t *testing.T) {
	rdb, err := redisx.Open(t.Context(), testinfra.StartRedis(t).URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = rdb.Close() })
	clk := clock.NewFake(time.Date(2026, 12, 9, 3, 0, 10, 0, time.UTC))
	l := ratelimit.New(rdb, clk)
	rule := ratelimit.Rule{Name: "login_ip", Limit: 3, Window: time.Minute}
	ctx := t.Context()

	for i := range 3 {
		res, err := l.Allow(ctx, rule, "10.0.0.1")
		require.NoError(t, err)
		assert.True(t, res.Allowed, "request %d", i+1)
	}
	res, err := l.Allow(ctx, rule, "10.0.0.1")
	require.NoError(t, err)
	assert.False(t, res.Allowed)
	assert.Equal(t, 50*time.Second, res.RetryAfter, "until the window ends")

	other, err := l.Allow(ctx, rule, "10.0.0.2")
	require.NoError(t, err)
	assert.True(t, other.Allowed, "keys are independent")

	clk.Advance(50 * time.Second)
	res, err = l.Allow(ctx, rule, "10.0.0.1")
	require.NoError(t, err)
	assert.True(t, res.Allowed, "new window")

	failed := ratelimit.Rule{Name: "login_email", Limit: 2, Window: time.Minute}
	res, err = l.Exceeded(ctx, failed, "a@b.co")
	require.NoError(t, err)
	assert.True(t, res.Allowed, "nothing counted yet")
	_, _ = l.Allow(ctx, failed, "a@b.co")
	res, _ = l.Exceeded(ctx, failed, "a@b.co")
	assert.True(t, res.Allowed, "1 of 2")
	_, _ = l.Allow(ctx, failed, "a@b.co")
	res, _ = l.Exceeded(ctx, failed, "a@b.co")
	assert.False(t, res.Allowed, "2 of 2 used: blocked before trying")
	assert.Positive(t, res.RetryAfter)

	keys, err := rdb.Keys(ctx, "rl:*").Result()
	require.NoError(t, err)
	for _, k := range keys {
		ttl, err := rdb.TTL(ctx, k).Result()
		require.NoError(t, err)
		assert.Positive(t, ttl, "every counter expires")
		assert.NotContains(t, k, "10.0.0.1", "raw keys (IPs, emails) are hashed")
	}
}
