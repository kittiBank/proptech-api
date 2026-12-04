package mq

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/kittiBank/proptech-api/internal/platform/httpx"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
)

// Processor makes consumers idempotent: Process runs fn at most once per (consumer, message id),
// in one transaction that also records the id. It returns false when the message was already handled.
// outbox.Inbox implements it with the processed_messages table.
type Processor interface {
	Process(ctx context.Context, consumer string, id uuid.UUID, fn func(ctx context.Context) error) (bool, error)
}

// RunnerConfig tunes the consumers.
type RunnerConfig struct {
	// Prefetch is how many unacked messages each queue holds; it is also how many it handles at once.
	Prefetch int
	// HandlerTimeout bounds one handler run.
	HandlerTimeout time.Duration
	// RetryDelays are the waits before each retry (5s, 1m, 10m); after the last one fails → DLQ.
	RetryDelays []time.Duration
}

// Runner consumes the queues and runs their handlers: ack after commit, retry with backoff
// through proptech.delayed, dead-letter after the last retry (ARCHITECTURE.md → Topology).
type Runner struct {
	conn *amqp.Connection
	pub  *Publisher
	proc Processor
	cfg  RunnerConfig
	log  *slog.Logger
}

// NewRunner returns a Runner that republishes retries and dead letters with pub.
func NewRunner(conn *amqp.Connection, pub *Publisher, proc Processor, cfg RunnerConfig, log *slog.Logger) *Runner {
	return &Runner{conn: conn, pub: pub, proc: proc, cfg: cfg, log: log}
}

// Run consumes every consumer's queue until ctx is cancelled, then lets in-flight handlers finish
// and returns nil. It returns an error if a channel closes underneath it (RabbitMQ gone): the
// worker then exits and its container restarts. The queues must exist (Declare).
func (r *Runner) Run(ctx context.Context, consumers []Consumer) error {
	if err := Validate(consumers); err != nil {
		return err
	}
	if len(consumers) == 0 {
		<-ctx.Done()
		return nil
	}
	errCh := make(chan error, len(consumers))
	var wg sync.WaitGroup
	for _, c := range consumers {
		wg.Go(func() { errCh <- r.consume(ctx, c) })
	}
	wg.Wait()
	close(errCh)
	var errs []error
	for err := range errCh {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// consume runs one queue with Prefetch handlers in parallel.
func (r *Runner) consume(ctx context.Context, c Consumer) error {
	ch, err := r.conn.Channel()
	if err != nil {
		return fmt.Errorf("%s: open channel: %w", c.Queue, err)
	}
	defer func() { _ = ch.Close() }()
	if err := ch.Qos(r.cfg.Prefetch, 0, false); err != nil {
		return fmt.Errorf("%s: qos: %w", c.Queue, err)
	}
	tag := "proptech-worker-" + c.Queue + "-" + uuid.NewString()[:8]
	deliveries, err := ch.Consume(c.Queue, tag, false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("%s: consume: %w", c.Queue, err)
	}

	stopped := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			// No new deliveries; the ones already buffered are requeued below.
			_ = ch.Cancel(tag, false)
		case <-stopped:
		}
	}()

	var wg sync.WaitGroup
	for range r.cfg.Prefetch {
		wg.Go(func() {
			for d := range deliveries {
				if ctx.Err() != nil {
					_ = d.Nack(false, true)
					continue
				}
				r.handle(ctx, c, d)
			}
		})
	}
	wg.Wait()
	close(stopped)
	if ctx.Err() != nil {
		return nil
	}
	return fmt.Errorf("%s: delivery channel closed", c.Queue)
}

// handle runs one delivery and always settles it: ack (done, duplicate, retried or dead-lettered)
// or nack with requeue when the retry could not be published.
func (r *Runner) handle(ctx context.Context, c Consumer, d amqp.Delivery) {
	attempt := attemptOf(d.Headers)
	log := r.log.With("queue", c.Queue, "message_id", d.MessageId, "type", d.Type, "attempt", attempt)
	if rid, ok := d.Headers[HeaderRequestID].(string); ok && rid != "" {
		log = log.With("request_id", rid)
		ctx = httpx.WithRequestID(ctx, rid)
	}
	ctx = logger.WithLogger(ctx, log)

	m, err := ParseMessage(d.Body)
	if err != nil {
		// Retrying can't fix a malformed body.
		r.deadLetter(ctx, log, c, d, attempt, err)
		return
	}

	// In-flight work finishes on shutdown, bounded by the handler timeout.
	hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.cfg.HandlerTimeout)
	defer cancel()
	start := time.Now()
	ran, err := r.process(hctx, c, m)
	if err == nil {
		if ran {
			log.InfoContext(ctx, "message handled", "duration_ms", time.Since(start).Milliseconds())
		} else {
			log.InfoContext(ctx, "duplicate message skipped")
		}
		r.settle(log, d.Ack(false))
		return
	}

	delay, ok := nextRetry(attempt, r.cfg.RetryDelays)
	if !ok {
		r.deadLetter(ctx, log, c, d, attempt, err)
		return
	}
	pub := republish(d, retryHeaders(d.Headers, attempt+1, delay, err.Error()))
	if perr := r.pub.Publish(context.WithoutCancel(ctx), ExchangeDelayed, RetryKey(c.Queue), pub); perr != nil {
		log.ErrorContext(ctx, "retry publish failed, requeued", "error", perr, "handler_error", err)
		r.settle(log, d.Nack(false, true))
		return
	}
	log.WarnContext(ctx, "message failed, retry scheduled", "error", err, "retry_in", delay.String())
	r.settle(log, d.Ack(false))
}

// process runs the handler through the Processor and turns a panic into an error.
func (r *Runner) process(ctx context.Context, c Consumer, m Message) (ran bool, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("handler panic: %v", p)
			logger.From(ctx).ErrorContext(ctx, "handler panic", "panic", p, "stack", string(debug.Stack()))
		}
	}()
	return r.proc.Process(ctx, c.Queue, m.ID, func(ctx context.Context) error { return c.Handle(ctx, m) })
}

// deadLetter sends d to proptech.dlx → <queue>.dlq and acks it, or requeues it if that fails.
func (r *Runner) deadLetter(ctx context.Context, log *slog.Logger, c Consumer, d amqp.Delivery, attempt int, cause error) {
	pub := republish(d, retryHeaders(d.Headers, attempt, 0, cause.Error()))
	if err := r.pub.Publish(context.WithoutCancel(ctx), ExchangeDLX, c.Queue, pub); err != nil {
		log.ErrorContext(ctx, "dead-letter publish failed, requeued", "error", err, "handler_error", cause)
		r.settle(log, d.Nack(false, true))
		return
	}
	log.ErrorContext(ctx, "message dead-lettered", "error", cause, "dlq", DeadLetterQueue(c.Queue))
	r.settle(log, d.Ack(false))
}

func (r *Runner) settle(log *slog.Logger, err error) {
	if err != nil {
		// The channel is gone; RabbitMQ redelivers the message, and processed_messages skips it if it was done.
		log.Warn("ack/nack failed", "error", err)
	}
}

// republish copies d's body and properties with new headers.
func republish(d amqp.Delivery, headers amqp.Table) amqp.Publishing {
	return amqp.Publishing{
		ContentType:  d.ContentType,
		DeliveryMode: amqp.Persistent,
		MessageId:    d.MessageId,
		Type:         d.Type,
		Timestamp:    d.Timestamp,
		Headers:      headers,
		Body:         d.Body,
	}
}
