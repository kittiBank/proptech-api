package testinfra

import (
	"context"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
)

// RedisImage is the Redis image used by integration tests; it must match compose.yaml (a unit test checks it).
const RedisImage = "redis:8.6-alpine"

// Redis is a running Redis for one test.
type Redis struct {
	// URL is a redis:// URL reachable from the test process.
	URL string
}

// StartRedis starts Redis and removes it when t finishes. It fails t on error.
func StartRedis(t testing.TB) *Redis {
	t.Helper()
	ctx := context.Background()

	c, err := tcredis.Run(ctx, RedisImage)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start redis: %v", err)
	}
	url, err := c.ConnectionString(ctx)
	if err != nil {
		t.Fatalf("redis url: %v", err)
	}
	return &Redis{URL: url}
}
