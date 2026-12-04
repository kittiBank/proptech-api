// Package redisx opens the Redis client (sessions, rate limits, locks, pub/sub).
package redisx

import (
	"context"
	"errors"
	"fmt"

	"github.com/redis/go-redis/v9"

	"github.com/kittiBank/proptech-api/internal/platform/health"
)

// Open connects to Redis at rawURL (redis://:password@host:6379/0) and pings it. Close it with Close.
func Open(ctx context.Context, rawURL string) (*redis.Client, error) {
	opt, err := redis.ParseURL(rawURL)
	if err != nil {
		// Parse errors can quote the URL, password included.
		return nil, errors.New("redis url: want redis://[:password@]host:port/db")
	}
	c := redis.NewClient(opt)
	if err := c.Ping(ctx).Err(); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("ping redis: %w", err)
	}
	return c, nil
}

// HealthCheck returns the /readyz check for Redis.
func HealthCheck(c *redis.Client) health.Checker {
	return health.CheckFunc("redis", func(ctx context.Context) error { return c.Ping(ctx).Err() })
}
