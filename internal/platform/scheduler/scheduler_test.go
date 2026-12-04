package scheduler

import (
	"context"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
)

type digest struct{}

func (digest) MessageType() string { return "saved_search.digest" }

func newTest(t *testing.T) *Scheduler {
	t.Helper()
	s, err := New(time.UTC, nil, discard)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Shutdown() })
	return s
}

func TestAdd_validates(t *testing.T) {
	s := newTest(t)
	fn := func(context.Context) error { return nil }
	require.NoError(t, s.Add("outbox.cleanup", "0 3 * * *", fn))

	assert.Error(t, s.Add("outbox.cleanup", "0 4 * * *", fn), "duplicate name")
	assert.Error(t, s.Add("bad.cron", "every day", fn))
	assert.Error(t, s.Add("", "0 3 * * *", fn))
	assert.Error(t, s.Add("no.fn", "0 3 * * *", nil))
}

type recordingPublisher struct {
	exchange, key string
	msg           mq.Message
}

func (p *recordingPublisher) PublishMessage(_ context.Context, exchange, key string, m mq.Message, _ amqp.Table) error {
	p.exchange, p.key, p.msg = exchange, key, m
	return nil
}

func TestPublishJob(t *testing.T) {
	pub := &recordingPublisher{}
	at := time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC)
	fn := PublishJob(pub, clock.NewFake(at), digest{})
	require.NoError(t, fn(t.Context()))

	assert.Equal(t, mq.ExchangeJobs, pub.exchange)
	assert.Equal(t, "saved_search.digest", pub.key)
	assert.Equal(t, "saved_search.digest", pub.msg.Type)
	assert.Equal(t, at, pub.msg.OccurredAt)
	assert.JSONEq(t, `{}`, string(pub.msg.Data))

	first := pub.msg.ID
	require.NoError(t, fn(t.Context()))
	assert.NotEqual(t, first, pub.msg.ID, "every tick is a new message")
}
