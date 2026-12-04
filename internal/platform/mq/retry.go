package mq

import (
	"maps"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// maxLastError caps x-last-error; handlers must not put personal data in their errors.
const maxLastError = 200

// nextRetry returns the delay before the next try after try number attempt failed, or false
// when the retries are used up. With delays 5s, 1m, 10m a message is tried 4 times, then dead-lettered.
func nextRetry(attempt int, delays []time.Duration) (time.Duration, bool) {
	if attempt < 1 || attempt > len(delays) {
		return 0, false
	}
	return delays[attempt-1], true
}

// attemptOf reads x-attempt: 1 on the first delivery.
func attemptOf(h amqp.Table) int {
	var n int64
	switch v := h[HeaderAttempt].(type) {
	case int32:
		n = int64(v)
	case int64:
		n = v
	case int:
		n = int64(v)
	}
	if n < 1 {
		return 1
	}
	return int(n)
}

// retryHeaders copies orig for a republish: attempt is the next try's number, delay its x-delay
// (0 = none, for dead letters), lastErr the reason it failed.
func retryHeaders(orig amqp.Table, attempt int, delay time.Duration, lastErr string) amqp.Table {
	h := maps.Clone(orig)
	if h == nil {
		h = amqp.Table{}
	}
	delete(h, HeaderDelay)
	h[HeaderAttempt] = int32(attempt) //nolint:gosec // attempt is small (number of retry delays + 1)
	if delay > 0 {
		h[HeaderDelay] = delay.Milliseconds()
	}
	if len(lastErr) > maxLastError {
		lastErr = lastErr[:maxLastError]
	}
	h[HeaderLastError] = lastErr
	return h
}
