//go:build integration

package outbox_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
	"github.com/kittiBank/proptech-api/internal/platform/outbox"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

var discard = slog.New(slog.DiscardHandler)

type viewingRequested struct {
	ViewingID string `json:"viewingId"`
}

func (viewingRequested) MessageType() string { return "viewing.requested" }

type expireViewing struct {
	ViewingID string `json:"viewingId"`
}

func (expireViewing) MessageType() string { return "viewing.expire" }

type outboxRow struct {
	ID          uuid.UUID
	Exchange    string
	RoutingKey  string
	Payload     string
	Headers     string
	DelayMs     *int64
	PublishedAt *time.Time
	Attempts    int
	LastError   *string
}

func rows(t *testing.T, g *gorm.DB) []outboxRow {
	t.Helper()
	var out []outboxRow
	require.NoError(t, g.Raw(`SELECT id, exchange, routing_key, payload::text, headers::text, delay_ms, published_at, attempts, last_error
		FROM outbox ORDER BY created_at, id`).Scan(&out).Error)
	return out
}

// fakePub records publishes; failNext makes the next publishes fail.
type fakePub struct {
	mu       sync.Mutex
	got      []amqp.Publishing
	keys     []string
	failNext int
}

func (p *fakePub) Publish(_ context.Context, exchange, key string, msg amqp.Publishing) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failNext > 0 {
		p.failNext--
		return errors.New("connection refused")
	}
	p.got = append(p.got, msg)
	p.keys = append(p.keys, exchange+"/"+key)
	return nil
}

func TestWriter_commitsWithTheData(t *testing.T) {
	g := testinfra.StartDB(t)
	tx := db.NewTxManager(g)
	clk := clock.NewFake(time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC))
	w := outbox.NewWriter(g, clk)

	// Rolled back: no message for data that was never saved.
	err := tx.Do(t.Context(), func(ctx context.Context) error {
		require.NoError(t, w.Event(ctx, viewingRequested{ViewingID: "v-0"}))
		return errors.New("slot taken")
	})
	require.Error(t, err)
	assert.Empty(t, rows(t, g))

	ctx := httpx.WithRequestID(t.Context(), "req_42")
	require.NoError(t, tx.Do(ctx, func(ctx context.Context) error {
		if err := w.Event(ctx, viewingRequested{ViewingID: "v-1"}); err != nil {
			return err
		}
		if err := w.Job(ctx, expireViewing{ViewingID: "v-1"}); err != nil {
			return err
		}
		return w.Delayed(ctx, expireViewing{ViewingID: "v-1"}, 24*time.Hour)
	}))

	got := rows(t, g)
	require.Len(t, got, 3)
	assert.Equal(t, mq.ExchangeEvents, got[0].Exchange)
	assert.Equal(t, "viewing.requested", got[0].RoutingKey)
	assert.JSONEq(t, `{"id":"`+got[0].ID.String()+`","type":"viewing.requested","occurredAt":"2026-12-04T09:00:00Z","data":{"viewingId":"v-1"}}`, got[0].Payload)
	assert.JSONEq(t, `{"x-request-id":"req_42"}`, got[0].Headers)
	assert.Nil(t, got[0].DelayMs)
	assert.Equal(t, mq.ExchangeJobs, got[1].Exchange)
	assert.Equal(t, mq.ExchangeDelayed, got[2].Exchange)
	require.NotNil(t, got[2].DelayMs)
	assert.Equal(t, int64(86_400_000), *got[2].DelayMs)
	for _, r := range got {
		assert.Nil(t, r.PublishedAt)
	}
}

func TestRelay_publishesAndRecordsFailures(t *testing.T) {
	g := testinfra.StartDB(t)
	tx := db.NewTxManager(g)
	clk := clock.NewFake(time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC))
	w := outbox.NewWriter(g, clk)
	require.NoError(t, tx.Do(httpx.WithRequestID(t.Context(), "req_7"), func(ctx context.Context) error {
		for i := range 3 {
			clk.Advance(time.Second)
			if err := w.Event(ctx, viewingRequested{ViewingID: string(rune('a' + i))}); err != nil {
				return err
			}
		}
		return w.Delayed(ctx, expireViewing{ViewingID: "v-1"}, time.Minute)
	}))

	pub := &fakePub{failNext: 1}
	relay := outbox.NewRelay(g, pub, clk, outbox.RelayConfig{Interval: time.Second, BatchSize: 10}, discard)

	n, err := relay.RelayOnce(t.Context())
	require.ErrorContains(t, err, "connection refused")
	assert.Equal(t, 0, n)
	got := rows(t, g)
	assert.Equal(t, 1, got[0].Attempts)
	require.NotNil(t, got[0].LastError)
	assert.Contains(t, *got[0].LastError, "connection refused")

	n, err = relay.RelayOnce(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 4, n)
	assert.Equal(t, []string{
		"proptech.events/viewing.requested", "proptech.events/viewing.requested",
		"proptech.events/viewing.requested", "proptech.delayed/viewing.expire",
	}, pub.keys, "oldest first")
	first := pub.got[0]
	assert.Equal(t, got[0].ID.String(), first.MessageId)
	assert.Equal(t, "viewing.requested", first.Type)
	assert.Equal(t, amqp.Persistent, first.DeliveryMode)
	assert.Equal(t, "req_7", first.Headers[mq.HeaderRequestID])
	assert.Equal(t, int64(60_000), pub.got[3].Headers[mq.HeaderDelay])
	for _, r := range rows(t, g) {
		assert.NotNil(t, r.PublishedAt, "every row marked sent")
	}

	n, err = relay.RelayOnce(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 0, n, "nothing is sent twice")
}

func TestRelay_concurrentRelaysSendEachRowOnce(t *testing.T) {
	g := testinfra.StartDB(t)
	tx := db.NewTxManager(g)
	w := outbox.NewWriter(g, clock.System())
	require.NoError(t, tx.Do(t.Context(), func(ctx context.Context) error {
		for range 300 {
			if err := w.Event(ctx, viewingRequested{ViewingID: "v"}); err != nil {
				return err
			}
		}
		return nil
	}))

	pub := &fakePub{}
	var wg sync.WaitGroup
	for range 3 {
		relay := outbox.NewRelay(g, pub, clock.System(), outbox.RelayConfig{Interval: time.Second, BatchSize: 25}, discard)
		wg.Go(func() {
			for {
				n, err := relay.RelayOnce(t.Context())
				assert.NoError(t, err)
				if n == 0 {
					return
				}
			}
		})
	}
	wg.Wait()

	seen := map[string]int{}
	for _, p := range pub.got {
		seen[p.MessageId]++
	}
	assert.Len(t, seen, 300)
	for id, n := range seen {
		assert.Equal(t, 1, n, id)
	}
}

func TestInbox_processesOnce(t *testing.T) {
	g := testinfra.StartDB(t)
	in := outbox.NewInbox(g, clock.System())
	id := ids.New()

	// A failed handler records nothing, so the retry runs it again.
	ran, err := in.Process(t.Context(), "search.events", id, func(context.Context) error { return errors.New("boom") })
	assert.True(t, ran)
	require.Error(t, err)

	calls := 0
	var runs []bool
	for range 2 {
		ran, err = in.Process(t.Context(), "search.events", id, func(ctx context.Context) error {
			calls++
			assert.True(t, db.InTx(ctx), "the handler runs in the inbox transaction")
			return nil
		})
		require.NoError(t, err)
		runs = append(runs, ran)
	}
	assert.Equal(t, []bool{true, false}, runs, "second delivery skipped")
	assert.Equal(t, 1, calls)

	ran, err = in.Process(t.Context(), "notification.events", id, func(context.Context) error { return nil })
	require.NoError(t, err)
	assert.True(t, ran, "each consumer handles the message once")
}

func TestInbox_handlerOutboxWritesCommitTogether(t *testing.T) {
	g := testinfra.StartDB(t)
	in := outbox.NewInbox(g, clock.System())
	w := outbox.NewWriter(g, clock.System())

	_, err := in.Process(t.Context(), "jobs.viewing.expire", ids.New(), func(ctx context.Context) error {
		require.NoError(t, w.Event(ctx, viewingRequested{ViewingID: "v-1"}))
		return errors.New("fail after writing")
	})
	require.Error(t, err)
	assert.Empty(t, rows(t, g), "follow-up event rolled back with the failed handler")
}

func TestCleaner(t *testing.T) {
	g := testinfra.StartDB(t)
	now := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	exec := func(sql string, args ...any) { require.NoError(t, g.Exec(sql, args...).Error) }
	exec(`INSERT INTO outbox (id, exchange, routing_key, payload, published_at) VALUES
		(?, 'proptech.events', 'a.b', '{}', ?),   -- sent 8 days ago: deleted
		(?, 'proptech.events', 'a.b', '{}', ?),   -- sent 6 days ago: kept
		(?, 'proptech.events', 'a.b', '{}', NULL) -- never sent: kept`,
		ids.New(), now.Add(-8*24*time.Hour), ids.New(), now.Add(-6*24*time.Hour), ids.New())
	exec(`INSERT INTO processed_messages (consumer, message_id, processed_at) VALUES
		('a.events', ?, ?), ('a.events', ?, ?)`,
		ids.New(), now.Add(-31*24*time.Hour), ids.New(), now.Add(-29*24*time.Hour))

	c := outbox.NewCleaner(g, clock.NewFake(now), 7*24*time.Hour, 30*24*time.Hour)
	n, err := c.CleanOutbox(t.Context())
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)
	assert.Len(t, rows(t, g), 2)

	n, err = c.CleanProcessed(t.Context())
	require.NoError(t, err)
	assert.Equal(t, int64(1), n)
	var left int64
	require.NoError(t, g.Raw(`SELECT count(*) FROM processed_messages`).Scan(&left).Error)
	assert.Equal(t, int64(1), left)
}

// TestEndToEnd: service writes → relay publishes → RabbitMQ → runner + inbox → handler, once.
func TestEndToEnd(t *testing.T) {
	g := testinfra.StartDB(t)
	rmq := testinfra.StartRabbitMQ(t)
	conn, err := mq.Dial(rmq.URL, "test")
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	got := make(chan mq.Message, 10)
	consumers := []mq.Consumer{
		mq.EventConsumer("notification.events", []string{"viewing.*"}, func(ctx context.Context, m mq.Message) error {
			assert.Equal(t, "req_e2e", httpx.RequestID(ctx), "request id travels with the message")
			got <- m
			return nil
		}),
	}
	ch, err := conn.Channel()
	require.NoError(t, err)
	require.NoError(t, mq.Declare(ch, consumers))
	require.NoError(t, ch.Close())
	pub, err := mq.NewPublisher(conn)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	relay := outbox.NewRelay(g, pub, clock.System(), outbox.RelayConfig{Interval: 50 * time.Millisecond, BatchSize: 10}, discard)
	runner := mq.NewRunner(conn, pub, outbox.NewInbox(g, clock.System()),
		mq.RunnerConfig{Prefetch: 2, HandlerTimeout: 5 * time.Second, RetryDelays: []time.Duration{50 * time.Millisecond}}, discard)
	var wg sync.WaitGroup
	wg.Go(func() { _ = relay.Run(ctx) })
	wg.Go(func() { _ = runner.Run(ctx, consumers) })
	defer wg.Wait()
	defer cancel()

	w := outbox.NewWriter(g, clock.System())
	require.NoError(t, db.NewTxManager(g).Do(httpx.WithRequestID(t.Context(), "req_e2e"), func(ctx context.Context) error {
		return w.Event(ctx, viewingRequested{ViewingID: "v-9"})
	}))

	select {
	case m := <-got:
		assert.Equal(t, "viewing.requested", m.Type)
		assert.JSONEq(t, `{"viewingId":"v-9"}`, string(m.Data))
	case <-time.After(15 * time.Second):
		t.Fatal("message not delivered")
	}
	assert.Eventually(t, func() bool {
		var n int64
		_ = g.Raw(`SELECT count(*) FROM processed_messages WHERE consumer = 'notification.events'`).Scan(&n).Error
		return n == 1
	}, 5*time.Second, 50*time.Millisecond)
}
