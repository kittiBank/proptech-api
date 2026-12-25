//go:build integration

package mq_test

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

	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

var discard = slog.New(slog.DiscardHandler)

// memProcessor is an in-memory Processor: same contract as outbox.Inbox, without Postgres. Like the
// Inbox's insert, a second delivery of a message waits until the first one is done.
type memProcessor struct {
	mu   sync.Mutex
	msgs map[string]*memMessage
}

type memMessage struct {
	mu   sync.Mutex
	done bool
}

func (p *memProcessor) Process(ctx context.Context, consumer string, id uuid.UUID, fn func(context.Context) error) (bool, error) {
	key := consumer + "/" + id.String()
	p.mu.Lock()
	m := p.msgs[key]
	if m == nil {
		m = &memMessage{}
		p.msgs[key] = m
	}
	p.mu.Unlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done {
		return false, nil
	}
	if err := fn(ctx); err != nil {
		return true, err
	}
	m.done = true
	return true, nil
}

type listingSubmitted struct {
	ListingID string `json:"listingId"`
}

func (listingSubmitted) MessageType() string { return "listing.submitted" }

type expireViewing struct {
	ViewingID string `json:"viewingId"`
}

func (expireViewing) MessageType() string { return "viewing.expire" }

// recorder collects handled messages per queue.
type recorder struct {
	mu   sync.Mutex
	got  map[string][]mq.Message
	seen chan string
}

func newRecorder() *recorder {
	return &recorder{got: map[string][]mq.Message{}, seen: make(chan string, 100)}
}

func (r *recorder) handler(queue string, fail func(attempt int) error) mq.Handler {
	var n int
	var mu sync.Mutex
	return func(_ context.Context, m mq.Message) error {
		mu.Lock()
		n++
		attempt := n
		mu.Unlock()
		r.mu.Lock()
		r.got[queue] = append(r.got[queue], m)
		r.mu.Unlock()
		r.seen <- queue
		if fail != nil {
			return fail(attempt)
		}
		return nil
	}
}

func (r *recorder) count(queue string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.got[queue])
}

type env struct {
	conn *amqp.Connection
	pub  *mq.Publisher
}

func setup(t *testing.T, consumers []mq.Consumer, delays []time.Duration) *env {
	t.Helper()
	rmq := testinfra.StartRabbitMQ(t)
	conn, err := mq.Dial(rmq.URL, "test")
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	ch, err := conn.Channel()
	require.NoError(t, err)
	require.NoError(t, mq.Declare(ch, consumers))
	require.NoError(t, mq.Declare(ch, consumers), "declare is idempotent")
	require.NoError(t, ch.Close())

	pub, err := mq.NewPublisher(conn)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	runner := mq.NewRunner(conn, pub, &memProcessor{msgs: map[string]*memMessage{}},
		mq.RunnerConfig{Prefetch: 2, HandlerTimeout: 5 * time.Second, RetryDelays: delays}, discard)
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx, consumers) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			assert.NoError(t, err, "runner stops cleanly")
		case <-time.After(10 * time.Second):
			t.Error("runner did not stop")
		}
	})
	return &env{conn: conn, pub: pub}
}

func publish(t *testing.T, e *env, exchange, key string, p mq.Payload, headers amqp.Table) mq.Message {
	t.Helper()
	m, err := mq.NewMessage(ids.New(), time.Now(), p)
	require.NoError(t, err)
	require.NoError(t, e.pub.PublishMessage(t.Context(), exchange, key, m, headers))
	return m
}

func waitFor(t *testing.T, r *recorder, queue string, n int) {
	t.Helper()
	deadline := time.After(20 * time.Second)
	for r.count(queue) < n {
		select {
		case <-r.seen:
		case <-deadline:
			t.Fatalf("%s: got %d messages, want %d", queue, r.count(queue), n)
		}
	}
}

// dlqCount reads how many messages sit in queue's DLQ.
func dlqMessages(t *testing.T, e *env, queue string) []amqp.Delivery {
	t.Helper()
	ch, err := e.conn.Channel()
	require.NoError(t, err)
	defer func() { _ = ch.Close() }()
	var out []amqp.Delivery
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		d, ok, err := ch.Get(mq.DeadLetterQueue(queue), true)
		require.NoError(t, err)
		if ok {
			out = append(out, d)
			continue
		}
		if len(out) > 0 {
			return out
		}
		time.Sleep(100 * time.Millisecond)
	}
	return out
}

func TestRunner_eventFanOutAndHeaders(t *testing.T) {
	r := newRecorder()
	e := setup(t, []mq.Consumer{
		mq.EventConsumer("trust.events", []string{"listing.submitted"}, r.handler("trust.events", nil)),
		mq.EventConsumer("search.events", []string{"listing.*"}, r.handler("search.events", nil)),
	}, []time.Duration{50 * time.Millisecond})

	m := publish(t, e, mq.ExchangeEvents, "listing.submitted", listingSubmitted{ListingID: "l-1"}, amqp.Table{mq.HeaderRequestID: "req_1"})
	waitFor(t, r, "trust.events", 1)
	waitFor(t, r, "search.events", 1)
	got := r.got["trust.events"][0]
	assert.Equal(t, m.ID, got.ID)
	assert.JSONEq(t, `{"listingId":"l-1"}`, string(got.Data))
}

func TestRunner_duplicateSkipped(t *testing.T) {
	r := newRecorder()
	e := setup(t, []mq.Consumer{
		mq.EventConsumer("search.events", []string{"listing.*"}, r.handler("search.events", nil)),
	}, []time.Duration{50 * time.Millisecond})

	m, err := mq.NewMessage(ids.New(), time.Now(), listingSubmitted{ListingID: "l-1"})
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, e.pub.PublishMessage(t.Context(), mq.ExchangeEvents, m.Type, m, nil))
	}
	waitFor(t, r, "search.events", 1)
	time.Sleep(500 * time.Millisecond)
	assert.Equal(t, 1, r.count("search.events"), "same id twice → handled once")
}

func TestRunner_retryReachesOnlyTheFailingQueue(t *testing.T) {
	r := newRecorder()
	e := setup(t, []mq.Consumer{
		mq.EventConsumer("notification.events", []string{"listing.*"}, r.handler("notification.events", func(attempt int) error {
			if attempt < 3 {
				return errors.New("smtp timeout")
			}
			return nil
		})),
		mq.EventConsumer("search.events", []string{"listing.*"}, r.handler("search.events", nil)),
	}, []time.Duration{50 * time.Millisecond, 50 * time.Millisecond, 50 * time.Millisecond})

	publish(t, e, mq.ExchangeEvents, "listing.submitted", listingSubmitted{ListingID: "l-1"}, nil)
	waitFor(t, r, "notification.events", 3)
	time.Sleep(500 * time.Millisecond)
	assert.Equal(t, 3, r.count("notification.events"), "failed twice, then succeeded")
	assert.Equal(t, 1, r.count("search.events"), "the retries never reached the queue that succeeded")
	assert.Empty(t, dlqMessages(t, e, "notification.events"))
}

func TestRunner_deadLetterAfterFourTries(t *testing.T) {
	r := newRecorder()
	e := setup(t, []mq.Consumer{
		mq.JobConsumer("photo.process", r.handler("jobs.photo.process", func(int) error {
			return errors.New("decode jpeg: bad header")
		})),
	}, []time.Duration{50 * time.Millisecond, 50 * time.Millisecond, 50 * time.Millisecond})

	m := publish(t, e, mq.ExchangeJobs, "photo.process", expireViewing{ViewingID: "x"}, amqp.Table{mq.HeaderRequestID: "req_9"})
	waitFor(t, r, "jobs.photo.process", 4)

	dead := dlqMessages(t, e, "jobs.photo.process")
	require.Len(t, dead, 1)
	assert.Equal(t, m.ID.String(), dead[0].MessageId)
	assert.Equal(t, int32(4), dead[0].Headers[mq.HeaderAttempt])
	assert.Equal(t, "decode jpeg: bad header", dead[0].Headers[mq.HeaderLastError])
	assert.Equal(t, "req_9", dead[0].Headers[mq.HeaderRequestID])
	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, 4, r.count("jobs.photo.process"), "1 try + 3 retries, then no more")
}

func TestRunner_malformedBodyGoesStraightToDLQ(t *testing.T) {
	r := newRecorder()
	e := setup(t, []mq.Consumer{
		mq.JobConsumer("photo.process", r.handler("jobs.photo.process", nil)),
	}, []time.Duration{50 * time.Millisecond})

	require.NoError(t, e.pub.Publish(t.Context(), mq.ExchangeJobs, "photo.process",
		amqp.Publishing{ContentType: "application/json", Body: []byte(`{"oops":`)}))
	dead := dlqMessages(t, e, "jobs.photo.process")
	require.Len(t, dead, 1)
	assert.Contains(t, dead[0].Headers[mq.HeaderLastError], "decode message")
	assert.Equal(t, 0, r.count("jobs.photo.process"))
}

func TestRunner_delayedJob(t *testing.T) {
	r := newRecorder()
	e := setup(t, []mq.Consumer{
		mq.JobConsumer("viewing.expire", r.handler("jobs.viewing.expire", nil)),
	}, nil)

	start := time.Now()
	publish(t, e, mq.ExchangeDelayed, "viewing.expire", expireViewing{ViewingID: "v-1"}, amqp.Table{mq.HeaderDelay: int64(1500)})
	waitFor(t, r, "jobs.viewing.expire", 1)
	assert.GreaterOrEqual(t, time.Since(start), 1400*time.Millisecond, "held by proptech.delayed")
}
