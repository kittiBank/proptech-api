// Package otp keeps one-time codes in Redis: 6 digits, short-lived, single use, a few tries each.
package otp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/redis/go-redis/v9"
)

// Config sets how codes behave.
type Config struct {
	TTL time.Duration
	// MaxTries wrong codes end the code; the user asks for a new one.
	MaxTries int
	// TestCode is accepted in place of the real code while the SMS provider is mocked. Empty = off.
	TestCode string
}

// Store issues and checks codes.
type Store struct {
	rdb redis.Cmdable
	cfg Config
}

// New returns a Store.
func New(rdb redis.Cmdable, cfg Config) *Store { return &Store{rdb: rdb, cfg: cfg} }

var codeSpace = big.NewInt(1_000_000)

// Issue makes a new code for key (the user) and subject (the phone it goes to), replacing the last one.
func (s *Store) Issue(ctx context.Context, key, subject string) (string, error) {
	n, err := rand.Int(rand.Reader, codeSpace)
	if err != nil {
		return "", fmt.Errorf("otp: random: %w", err)
	}
	code := fmt.Sprintf("%06d", n)
	_, err = s.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.Del(ctx, redisKey(key))
		p.HSet(ctx, redisKey(key), "hash", hash(key, subject, code), "test", hash(key, subject, s.cfg.TestCode), "tries", 0)
		p.PExpire(ctx, redisKey(key), s.cfg.TTL)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("otp issue: %w", err)
	}
	return code, nil
}

// verify checks and counts in one step, so parallel guesses can't get extra tries. It never writes
// to an expired key, which would come back without a TTL.
// KEYS[1] code; ARGV[1] hash; ARGV[2] max tries; ARGV[3] "1" when the test code is allowed.
var verify = redis.NewScript(`
local v = redis.call('HMGET', KEYS[1], 'hash', 'test')
if not v[1] then return 0 end
if v[1] == ARGV[1] or (ARGV[3] == '1' and v[2] == ARGV[1]) then
  redis.call('DEL', KEYS[1])
  return 1
end
if redis.call('HINCRBY', KEYS[1], 'tries', 1) >= tonumber(ARGV[2]) then redis.call('DEL', KEYS[1]) end
return 0`)

// Verify reports whether code is the one issued for key and subject, and uses it up.
func (s *Store) Verify(ctx context.Context, key, subject, code string) (bool, error) {
	test := "0"
	if s.cfg.TestCode != "" {
		test = "1"
	}
	n, err := verify.Run(ctx, s.rdb, []string{redisKey(key)}, hash(key, subject, code), s.cfg.MaxTries, test).Int()
	if err != nil && !errors.Is(err, redis.Nil) {
		return false, fmt.Errorf("otp verify: %w", err)
	}
	return n == 1, nil
}

func redisKey(key string) string { return "otp:" + key }

func hash(key, subject, code string) string {
	sum := sha256.Sum256([]byte(key + "|" + subject + "|" + code))
	return hex.EncodeToString(sum[:])
}
