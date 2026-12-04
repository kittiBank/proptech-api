package mq

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func noop(context.Context, Message) error { return nil }

func TestEventConsumer(t *testing.T) {
	c := EventConsumer("notification.events", []string{"viewing.*", "order.paid"}, noop)
	assert.Equal(t, "notification.events", c.Queue)
	assert.Equal(t, []Binding{
		{Exchange: ExchangeEvents, Key: "viewing.*"},
		{Exchange: ExchangeEvents, Key: "order.paid"},
	}, c.Bindings)
	require.NoError(t, Validate([]Consumer{c}))
}

func TestJobConsumer(t *testing.T) {
	c := JobConsumer("viewing.expire", noop)
	assert.Equal(t, "jobs.viewing.expire", c.Queue)
	assert.Equal(t, []Binding{
		{Exchange: ExchangeJobs, Key: "viewing.expire"},
		{Exchange: ExchangeDelayed, Key: "viewing.expire"},
	}, c.Bindings, "now and delayed jobs reach the same queue")
	require.NoError(t, Validate([]Consumer{c}))
}

func TestRetryAndDeadLetterKeys(t *testing.T) {
	assert.Equal(t, "retry.notification.events", RetryKey("notification.events"))
	assert.Equal(t, "notification.events.dlq", DeadLetterQueue("notification.events"))
}

func TestValidate(t *testing.T) {
	ok := JobConsumer("photo.process", noop)
	for name, cs := range map[string][]Consumer{
		"duplicate queue": {ok, JobConsumer("photo.process", noop)},
		"no handler":      {{Queue: "jobs.x.y", Bindings: ok.Bindings}},
		"no bindings":     {{Queue: "jobs.x.y", Handle: noop}},
		"bad queue name":  {{Queue: "Jobs X", Bindings: ok.Bindings, Handle: noop}},
		"bad job name":    {JobConsumer("photo", noop)},
		"unknown exchange": {{Queue: "a.events", Handle: noop,
			Bindings: []Binding{{Exchange: "amq.topic", Key: "a.b"}}}},
		"bad event pattern":       {EventConsumer("a.events", []string{"listing .*"}, noop)},
		"retry key bound by hand": {{Queue: "a.events", Handle: noop, Bindings: []Binding{{Exchange: ExchangeDelayed, Key: "retry.a.events"}}}},
	} {
		assert.Error(t, Validate(cs), name)
	}
	assert.NoError(t, Validate(nil), "a worker with no consumers is valid")
}
