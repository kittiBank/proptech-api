// Package ratelimit counts requests per key in Redis (fixed windows) so every API instance shares
// the same limits: login and register per IP, resend per user.
package ratelimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
)

// Rule is one limit: at most Limit requests per Window for each key.
type Rule struct {
	Name   string // part of the Redis key, e.g. "login_ip"
	Limit  int
	Window time.Duration
}

// Validate rejects rules that would never or always block.
func (r Rule) Validate() error {
	if r.Name == "" || r.Limit < 1 || r.Window < time.Second {
		return fmt.Errorf("rate limit %q: want a name, limit >= 1 and window >= 1s", r.Name)
	}
	return nil
}

// Result says whether the request may go on, and if not, when to retry.
type Result struct {
	Allowed    bool
	RetryAfter time.Duration
}

// Checker is what services depend on; tests use Unlimited or a fake.
type Checker interface {
	// Allow counts one request and says whether it is within the limit.
	Allow(ctx context.Context, rule Rule, key string) (Result, error)
	// Exceeded says whether key is already over the limit, without counting (e.g. check failed
	// logins before trying, count only the failures with Allow).
	Exceeded(ctx context.Context, rule Rule, key string) (Result, error)
}

// Limiter is the Redis-backed Checker.
type Limiter struct {
	rdb redis.Cmdable
	clk clock.Clock
}

// New returns a Limiter. nil clk = system clock.
func New(rdb redis.Cmdable, clk clock.Clock) *Limiter {
	if clk == nil {
		clk = clock.System()
	}
	return &Limiter{rdb: rdb, clk: clk}
}

// Allow counts one request for key under rule. The key (an IP, an email) is hashed before it goes
// to Redis, so no personal data sits there.
func (l *Limiter) Allow(ctx context.Context, rule Rule, key string) (Result, error) {
	if err := rule.Validate(); err != nil {
		return Result{}, err
	}
	k, retry := l.key(rule, key)
	var incr *redis.IntCmd
	_, err := l.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		incr = p.Incr(ctx, k)
		p.ExpireNX(ctx, k, rule.Window+time.Second)
		return nil
	})
	if err != nil {
		return Result{}, fmt.Errorf("rate limit: %w", err)
	}
	if incr.Val() > int64(rule.Limit) {
		return Result{Allowed: false, RetryAfter: retry}, nil
	}
	return Result{Allowed: true}, nil
}

// Exceeded reports whether key has already used up the limit in this window.
func (l *Limiter) Exceeded(ctx context.Context, rule Rule, key string) (Result, error) {
	if err := rule.Validate(); err != nil {
		return Result{}, err
	}
	k, retry := l.key(rule, key)
	n, err := l.rdb.Get(ctx, k).Int64()
	if err != nil && !errors.Is(err, redis.Nil) {
		return Result{}, fmt.Errorf("rate limit: %w", err)
	}
	if n >= int64(rule.Limit) {
		return Result{Allowed: false, RetryAfter: retry}, nil
	}
	return Result{Allowed: true}, nil
}

// key returns the Redis key for this window and the time left in it.
func (l *Limiter) key(rule Rule, key string) (string, time.Duration) {
	now := l.clk.Now()
	start := now.Truncate(rule.Window)
	sum := sha256.Sum256([]byte(key))
	return fmt.Sprintf("rl:%s:%s:%d", rule.Name, hex.EncodeToString(sum[:12]), start.Unix()), start.Add(rule.Window).Sub(now)
}

// Unlimited allows everything (tests, tools).
type Unlimited struct{}

// Allow always allows.
func (Unlimited) Allow(context.Context, Rule, string) (Result, error) {
	return Result{Allowed: true}, nil
}

// Exceeded is never true.
func (Unlimited) Exceeded(context.Context, Rule, string) (Result, error) {
	return Result{Allowed: true}, nil
}
