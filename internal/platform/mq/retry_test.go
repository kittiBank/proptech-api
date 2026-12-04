package mq

import (
	"strings"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/assert"
)

func TestNextRetry(t *testing.T) {
	delays := []time.Duration{5 * time.Second, time.Minute, 10 * time.Minute}
	for _, tc := range []struct {
		attempt int
		delay   time.Duration
		retry   bool
	}{
		{1, 5 * time.Second, true},
		{2, time.Minute, true},
		{3, 10 * time.Minute, true},
		{4, 0, false}, // 3 retries used: 4th failure goes to the DLQ
		{9, 0, false},
	} {
		d, ok := nextRetry(tc.attempt, delays)
		assert.Equal(t, tc.retry, ok, "attempt %d", tc.attempt)
		assert.Equal(t, tc.delay, d, "attempt %d", tc.attempt)
	}
	_, ok := nextRetry(1, nil)
	assert.False(t, ok, "no delays = no retries")
}

func TestAttemptOf(t *testing.T) {
	for name, tc := range map[string]struct {
		h    amqp.Table
		want int
	}{
		"first delivery": {nil, 1},
		"int32":          {amqp.Table{HeaderAttempt: int32(3)}, 3},
		"int64":          {amqp.Table{HeaderAttempt: int64(2)}, 2},
		"int":            {amqp.Table{HeaderAttempt: 4}, 4},
		"garbage":        {amqp.Table{HeaderAttempt: "x"}, 1},
		"zero":           {amqp.Table{HeaderAttempt: int32(0)}, 1},
		"negative":       {amqp.Table{HeaderAttempt: int64(-2)}, 1},
	} {
		assert.Equal(t, tc.want, attemptOf(tc.h), name)
	}
}

func TestRetryHeaders(t *testing.T) {
	orig := amqp.Table{HeaderRequestID: "req_1", HeaderDelay: int64(86_400_000)}
	h := retryHeaders(orig, 2, 90*time.Second, "smtp timeout")

	assert.Equal(t, int32(2), h[HeaderAttempt])
	assert.Equal(t, int64(90_000), h[HeaderDelay], "the retry delay replaces the original x-delay")
	assert.Equal(t, "smtp timeout", h[HeaderLastError])
	assert.Equal(t, "req_1", h[HeaderRequestID])
	assert.Equal(t, int64(86_400_000), orig[HeaderDelay], "original headers are not changed")

	dl := retryHeaders(orig, 4, 0, strings.Repeat("x", 500))
	assert.NotContains(t, dl, HeaderDelay, "dead letters are not delayed")
	assert.Len(t, dl[HeaderLastError], maxLastError)
}
