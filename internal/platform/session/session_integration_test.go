//go:build integration

package session_test

import (
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/redisx"
	"github.com/kittiBank/proptech-api/internal/platform/session"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

var cfg = session.Config{Prefix: "sess", IdleTTL: time.Hour, RememberIdleTTL: 10 * time.Hour, MaxLifetime: 20 * time.Hour}

func setup(t *testing.T) (*session.Store, *clock.Fake, *redis.Client) {
	t.Helper()
	rdb, err := redisx.Open(t.Context(), testinfra.StartRedis(t).URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = rdb.Close() })
	clk := clock.NewFake(time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC))
	return session.NewStore(rdb, cfg, clk), clk, rdb
}

func TestStore_createGetDelete(t *testing.T) {
	s, _, rdb := setup(t)
	ctx := t.Context()
	user := ids.New()

	tok, sess, err := s.Create(ctx, user, true, "Mac, Chrome")
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(tok), 43, "256-bit token")
	assert.Len(t, sess.CSRF, 43)
	assert.NotEqual(t, tok, sess.CSRF)

	keys, err := rdb.Keys(ctx, "sess:*").Result()
	require.NoError(t, err)
	for _, k := range keys {
		assert.NotContains(t, k, tok, "Redis keys hold a hash of the token, never the token")
	}

	got, err := s.Get(ctx, tok)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, user, got.UserID)
	assert.Equal(t, sess.CSRF, got.CSRF)
	assert.True(t, got.Remember)
	assert.Equal(t, "Mac, Chrome", got.Device)

	require.NoError(t, s.Delete(ctx, tok))
	got, err = s.Get(ctx, tok)
	require.NoError(t, err)
	assert.Nil(t, got)

	got, err = s.Get(ctx, "unknown")
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestStore_idleExpiryAndSliding(t *testing.T) {
	s, clk, rdb := setup(t)
	ctx := t.Context()
	tok, _, err := s.Create(ctx, ids.New(), false, "Mac, Chrome")
	require.NoError(t, err)

	ttl := keyTTL(t, rdb)
	assert.InDelta(t, time.Hour.Seconds(), ttl.Seconds(), 2, "not remembered: short idle TTL")

	clk.Advance(30 * time.Minute)
	got, err := s.Get(ctx, tok)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.True(t, got.Touched, "activity slides the idle timeout")
	assert.InDelta(t, time.Hour.Seconds(), keyTTL(t, rdb).Seconds(), 2)

	clk.Advance(10 * time.Second)
	got, err = s.Get(ctx, tok)
	require.NoError(t, err)
	assert.False(t, got.Touched, "touched at most once a minute")
}

func TestStore_maxLifetime(t *testing.T) {
	s, clk, _ := setup(t)
	ctx := t.Context()
	tok, _, err := s.Create(ctx, ids.New(), true, "Mac, Chrome")
	require.NoError(t, err)
	for range 3 { // stay active past the max lifetime
		clk.Advance(9 * time.Hour)
		_, err = s.Get(ctx, tok)
		require.NoError(t, err)
	}
	got, err := s.Get(ctx, tok)
	require.NoError(t, err)
	assert.Nil(t, got, "27 h > 20 h max lifetime, however active")
}

func TestStore_deleteUserKeepsCurrent(t *testing.T) {
	s, _, _ := setup(t)
	ctx := t.Context()
	user, other := ids.New(), ids.New()
	a, _, _ := s.Create(ctx, user, true, "Mac, Chrome")
	b, _, _ := s.Create(ctx, user, false, "Mac, Chrome")
	c, _, _ := s.Create(ctx, other, true, "Mac, Chrome")

	n, err := s.DeleteUser(ctx, user, a)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assertAlive(t, s, a, true)
	assertAlive(t, s, b, false)
	assertAlive(t, s, c, true)

	n, err = s.DeleteUser(ctx, user, "")
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assertAlive(t, s, a, false)
}

func assertAlive(t *testing.T, s *session.Store, tok string, want bool) {
	t.Helper()
	got, err := s.Get(t.Context(), tok)
	require.NoError(t, err)
	assert.Equal(t, want, got != nil)
}

func keyTTL(t *testing.T, rdb *redis.Client) time.Duration {
	t.Helper()
	keys, err := rdb.Keys(t.Context(), "sess:s:*").Result()
	require.NoError(t, err)
	require.Len(t, keys, 1)
	ttl, err := rdb.TTL(t.Context(), keys[0]).Result()
	require.NoError(t, err)
	return ttl
}

func TestStore_List(t *testing.T) {
	s, clk, rdb := setup(t)
	ctx := t.Context()
	user := ids.New()
	_, first, err := s.Create(ctx, user, true, "Mac, Chrome")
	require.NoError(t, err)
	clk.Advance(time.Minute)
	_, second, err := s.Create(ctx, user, false, "Mac, Chrome")
	require.NoError(t, err)
	_, _, err = s.Create(ctx, ids.New(), true, "Mac, Chrome")
	require.NoError(t, err)

	got, err := s.List(ctx, user)
	require.NoError(t, err)
	require.Len(t, got, 2, "only this user's")
	assert.Equal(t, []string{second.ID, first.ID}, []string{got[0].ID, got[1].ID}, "newest first")

	require.NoError(t, rdb.Del(ctx, "sess:s:"+second.ID).Err()) // expired
	got, err = s.List(ctx, user)
	require.NoError(t, err)
	assert.Len(t, got, 1)
	n, err := rdb.SCard(ctx, "sess:u:"+user.String()).Result()
	require.NoError(t, err)
	assert.Equal(t, int64(1), n, "dropped from the index")
}
