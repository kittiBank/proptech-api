//go:build integration

package otp_test

import (
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/otp"
	"github.com/kittiBank/proptech-api/internal/platform/redisx"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

func setup(t *testing.T, testCode string) (*otp.Store, *redis.Client) {
	t.Helper()
	rdb, err := redisx.Open(t.Context(), testinfra.StartRedis(t).URL)
	require.NoError(t, err)
	t.Cleanup(func() { _ = rdb.Close() })
	return otp.New(rdb, otp.Config{TTL: time.Minute, MaxTries: 3, TestCode: testCode}), rdb
}

func wrong(code string) string {
	if code == "111111" {
		return "222222"
	}
	return "111111"
}

func TestStore(t *testing.T) {
	s, rdb := setup(t, "")
	ctx := t.Context()
	verify := func(key, subject, code string) bool {
		ok, err := s.Verify(ctx, key, subject, code)
		require.NoError(t, err)
		return ok
	}

	code, err := s.Issue(ctx, "u1", "0812345678")
	require.NoError(t, err)
	assert.Regexp(t, `^\d{6}$`, code)
	stored, err := rdb.HGetAll(ctx, "otp:u1").Result()
	require.NoError(t, err)
	for _, v := range stored {
		assert.NotContains(t, v, code, "only a hash is stored")
	}
	ttl, err := rdb.TTL(ctx, "otp:u1").Result()
	require.NoError(t, err)
	assert.Positive(t, ttl)

	assert.False(t, verify("u2", "0812345678", code), "another user's code")
	assert.False(t, verify("u1", "0899999999", code), "the phone changed since")
	assert.False(t, verify("u1", "0812345678", wrong(code)))
	assert.True(t, verify("u1", "0812345678", code))
	assert.False(t, verify("u1", "0812345678", code), "single use")

	code, err = s.Issue(ctx, "u1", "0812345678")
	require.NoError(t, err)
	for range 3 {
		assert.False(t, verify("u1", "0812345678", wrong(code)))
	}
	assert.False(t, verify("u1", "0812345678", code), "gone after MaxTries wrong codes")

	code, err = s.Issue(ctx, "u1", "0812345678")
	require.NoError(t, err)
	require.NoError(t, rdb.Del(ctx, "otp:u1").Err())
	assert.False(t, verify("u1", "0812345678", code), "expired")
	n, err := rdb.Exists(ctx, "otp:u1").Result()
	require.NoError(t, err)
	assert.Zero(t, n, "a wrong try after expiry leaves no key behind")
	assert.False(t, verify("u1", "0812345678", "000000"), "no test code configured")
}

func TestStore_testCode(t *testing.T) {
	s, _ := setup(t, "000000")
	ok, err := s.Verify(t.Context(), "u1", "0812345678", "000000")
	require.NoError(t, err)
	assert.False(t, ok, "a code must have been requested")
	_, err = s.Issue(t.Context(), "u1", "0812345678")
	require.NoError(t, err)
	ok, err = s.Verify(t.Context(), "u1", "0812345678", "000000")
	require.NoError(t, err)
	assert.True(t, ok)
}
