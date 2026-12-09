// Package devoutbox keeps the last messages the SMS and LINE mock adapters "sent", so developers
// can read an OTP or a LINE notification at GET /v1/dev/outbox. Local and staging only.
//
// It lives in Redis because SMS is sent by the API and LINE by the worker (two processes).
package devoutbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
)

// Key is the Redis list holding the entries, newest first.
const Key = "dev:outbox"

// Channel is how a mock message went out.
type Channel string

// Channels, the same strings as the API (`channel` in GET /dev/outbox).
const (
	SMS  Channel = "sms"
	LINE Channel = "line"
)

// Valid reports whether c is a known channel.
func (c Channel) Valid() bool { return c == SMS || c == LINE }

// Entry is one message a mock sent.
type Entry struct {
	Channel Channel   `json:"channel"`
	To      string    `json:"to"`
	Body    string    `json:"body"`
	SentAt  time.Time `json:"sentAt"`
}

// Store records and lists mock messages in a capped Redis list that expires when unused.
type Store struct {
	rdb redis.Cmdable
	max int64
	ttl time.Duration
	clk clock.Clock
}

// New returns a Store keeping the newest max entries for ttl after the last write. nil clk = system clock.
func New(rdb redis.Cmdable, maxEntries int, ttl time.Duration, clk clock.Clock) (*Store, error) {
	if maxEntries < 1 {
		return nil, errors.New("DEV_OUTBOX_MAX must be >= 1")
	}
	if ttl <= 0 {
		return nil, errors.New("DEV_OUTBOX_TTL must be > 0")
	}
	if clk == nil {
		clk = clock.System()
	}
	return &Store{rdb: rdb, max: int64(maxEntries), ttl: ttl, clk: clk}, nil
}

// Record adds a message. Mock SMS and LINE adapters call it instead of sending.
func (s *Store) Record(ctx context.Context, ch Channel, to, body string) error {
	if !ch.Valid() {
		return fmt.Errorf("devoutbox: unknown channel %q", ch)
	}
	b, err := json.Marshal(Entry{Channel: ch, To: to, Body: body, SentAt: s.clk.Now().UTC()})
	if err != nil {
		return err
	}
	_, err = s.rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.LPush(ctx, Key, b)
		p.LTrim(ctx, Key, 0, s.max-1)
		p.Expire(ctx, Key, s.ttl)
		return nil
	})
	if err != nil {
		return fmt.Errorf("devoutbox record: %w", err)
	}
	return nil
}

// List returns the kept messages, newest first. Unreadable entries are skipped.
func (s *Store) List(ctx context.Context) ([]Entry, error) {
	raw, err := s.rdb.LRange(ctx, Key, 0, s.max-1).Result()
	if err != nil {
		return nil, fmt.Errorf("devoutbox list: %w", err)
	}
	out := make([]Entry, 0, len(raw))
	for _, r := range raw {
		var e Entry
		if json.Unmarshal([]byte(r), &e) == nil {
			out = append(out, e)
		}
	}
	return out, nil
}
