//go:build integration

package devoutbox_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/integrations/devoutbox"
	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/redisx"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

func TestStore_recordAndList(t *testing.T) {
	rdb, err := redisx.Open(t.Context(), testinfra.StartRedis(t).URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = rdb.Close() })

	clk := clock.NewFake(time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC))
	s, err := devoutbox.New(rdb, 3, time.Hour, clk)
	require.NoError(t, err)
	ctx := t.Context()

	got, err := s.List(ctx)
	require.NoError(t, err)
	assert.Empty(t, got)

	for i, body := range []string{"OTP 111111", "OTP 222222", "OTP 333333", "มีข้อความใหม่"} {
		ch := devoutbox.SMS
		if i == 3 {
			ch = devoutbox.LINE
		}
		require.NoError(t, s.Record(ctx, ch, "0812345678", body))
		clk.Advance(time.Minute)
	}

	got, err = s.List(ctx)
	require.NoError(t, err)
	require.Len(t, got, 3, "capped at max")
	assert.Equal(t, devoutbox.Entry{
		Channel: devoutbox.LINE, To: "0812345678", Body: "มีข้อความใหม่",
		SentAt: time.Date(2026, 12, 9, 3, 3, 0, 0, time.UTC),
	}, got[0], "newest first")
	assert.Equal(t, "OTP 222222", got[2].Body, "oldest dropped")

	ttl, err := rdb.TTL(ctx, devoutbox.Key).Result()
	require.NoError(t, err)
	assert.Greater(t, ttl, 59*time.Minute)

	assert.Error(t, s.Record(ctx, "email", "x", "y"), "unknown channel")
}

func TestStore_skipsBadEntries(t *testing.T) {
	rdb, err := redisx.Open(t.Context(), testinfra.StartRedis(t).URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = rdb.Close() })
	s, err := devoutbox.New(rdb, 10, time.Hour, nil)
	require.NoError(t, err)

	require.NoError(t, rdb.LPush(t.Context(), devoutbox.Key, "not json").Err())
	require.NoError(t, s.Record(t.Context(), devoutbox.SMS, "081", "ok"))
	got, err := s.List(t.Context())
	require.NoError(t, err)
	require.Len(t, got, 1)
}
