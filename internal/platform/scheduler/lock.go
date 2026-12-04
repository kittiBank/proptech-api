package scheduler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/redis/go-redis/v9"
)

// ErrLocked is returned when another worker instance has already taken this run.
var ErrLocked = errors.New("scheduled job already taken by another worker")

// RedisLocker is the gocron distributed lock: the first instance to SET NX the job's key runs it.
//
// The key is not deleted after the run; it expires after ttl. Releasing it at once would let an
// instance whose timer fires a few ms later take the same run again. So ttl must be longer than
// the clock drift between instances and shorter than the most frequent job's interval.
type RedisLocker struct {
	rdb    *redis.Client
	ttl    time.Duration
	prefix string
}

// NewRedisLocker returns a locker with keys "scheduler:lock:<job>".
func NewRedisLocker(rdb *redis.Client, ttl time.Duration) *RedisLocker {
	return &RedisLocker{rdb: rdb, ttl: ttl, prefix: "scheduler:lock:"}
}

// Lock takes the run of job key, or returns ErrLocked.
func (l *RedisLocker) Lock(ctx context.Context, key string) (gocron.Lock, error) {
	ok, err := l.rdb.SetNX(ctx, l.prefix+key, "1", l.ttl).Result()
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", key, err)
	}
	if !ok {
		return nil, ErrLocked
	}
	return expiringLock{}, nil
}

// expiringLock is released by its TTL (see RedisLocker).
type expiringLock struct{}

func (expiringLock) Unlock(context.Context) error { return nil }
