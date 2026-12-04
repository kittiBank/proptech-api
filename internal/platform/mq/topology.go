package mq

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Exchanges (ARCHITECTURE.md → Topology).
const (
	// ExchangeEvents (topic) fans domain events out to every interested module; key = event type.
	ExchangeEvents = "proptech.events"
	// ExchangeJobs (direct) sends a background job to its one queue; key = job name.
	ExchangeJobs = "proptech.jobs"
	// ExchangeDelayed (x-delayed-message, direct) holds a message for its x-delay header: delayed jobs
	// (key = job name) and retries (key = RetryKey(queue), so only the queue that failed gets it).
	ExchangeDelayed = "proptech.delayed"
	// ExchangeDLX (topic) takes dead letters; key = the queue that gave up, bound to its DeadLetterQueue.
	ExchangeDLX = "proptech.dlx"
)

// Handler handles one message. Returning an error retries it (then dead-letters it). It runs inside
// the consumer's transaction (see Processor), so DB writes and outbox messages commit with the ack.
type Handler func(ctx context.Context, m Message) error

// Binding routes messages from an exchange to a queue.
type Binding struct {
	Exchange string
	Key      string
}

// Consumer is one queue and the handler for its messages. Build it with EventConsumer or JobConsumer.
type Consumer struct {
	// Queue is `<module>.events` or `jobs.<name>`; it is also the consumer name in processed_messages.
	Queue    string
	Bindings []Binding
	Handle   Handler
}

// EventConsumer consumes domain events whose type matches one of the topic patterns ("listing.*").
func EventConsumer(queue string, patterns []string, h Handler) Consumer {
	bs := make([]Binding, len(patterns))
	for i, p := range patterns {
		bs[i] = Binding{Exchange: ExchangeEvents, Key: p}
	}
	return Consumer{Queue: queue, Bindings: bs, Handle: h}
}

// JobConsumer consumes the job `name` from queue jobs.<name>, sent now (proptech.jobs) or later (proptech.delayed).
func JobConsumer(name string, h Handler) Consumer {
	return Consumer{
		Queue:    "jobs." + name,
		Bindings: []Binding{{Exchange: ExchangeJobs, Key: name}, {Exchange: ExchangeDelayed, Key: name}},
		Handle:   h,
	}
}

// RetryKey is the proptech.delayed routing key that brings a retried message back to queue only.
func RetryKey(queue string) string { return "retry." + queue }

// DeadLetterQueue is where queue's messages go after the last retry (inspect and replay by hand).
func DeadLetterQueue(queue string) string { return queue + ".dlq" }

var (
	queuePattern   = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z0-9_]+)+$`)
	patternPattern = regexp.MustCompile(`^([a-z0-9_]+|\*|#)(\.([a-z0-9_]+|\*|#))*$`)
)

// Validate checks consumers before anything is declared: unique well-formed queues, a handler,
// bindings to our exchanges only, and no hand-made retry bindings.
func Validate(consumers []Consumer) error {
	var errs []error
	seen := map[string]bool{}
	for _, c := range consumers {
		if !queuePattern.MatchString(c.Queue) {
			errs = append(errs, fmt.Errorf("queue %q: want lowercase dot-separated words", c.Queue))
		}
		if seen[c.Queue] {
			errs = append(errs, fmt.Errorf("queue %q is registered twice", c.Queue))
		}
		seen[c.Queue] = true
		if c.Handle == nil {
			errs = append(errs, fmt.Errorf("queue %q has no handler", c.Queue))
		}
		if len(c.Bindings) == 0 {
			errs = append(errs, fmt.Errorf("queue %q has no bindings", c.Queue))
		}
		for _, b := range c.Bindings {
			switch {
			case b.Exchange != ExchangeEvents && b.Exchange != ExchangeJobs && b.Exchange != ExchangeDelayed:
				errs = append(errs, fmt.Errorf("queue %q: exchange %q is not an app exchange", c.Queue, b.Exchange))
			case strings.HasPrefix(b.Key, "retry."):
				errs = append(errs, fmt.Errorf("queue %q: retry bindings are added automatically", c.Queue))
			case b.Exchange == ExchangeEvents && !patternPattern.MatchString(b.Key):
				errs = append(errs, fmt.Errorf("queue %q: bad event pattern %q", c.Queue, b.Key))
			case b.Exchange != ExchangeEvents && !ValidType(b.Key):
				errs = append(errs, fmt.Errorf("queue %q: bad job name %q", c.Queue, b.Key))
			}
		}
	}
	return errors.Join(errs...)
}

// Declare creates the exchanges and, for each consumer, its queue, bindings, retry binding and DLQ.
// It is idempotent: the worker runs it on every start.
//
// Queues are durable quorum queues. Each also dead-letters to proptech.dlx (key = queue) as a safety
// net: a message RabbitMQ gives up on (delivery limit, e.g. a worker that keeps crashing on it)
// still lands in the DLQ.
func Declare(ch *amqp.Channel, consumers []Consumer) error {
	if err := Validate(consumers); err != nil {
		return err
	}
	exchanges := []struct {
		name, kind string
		args       amqp.Table
	}{
		{ExchangeEvents, amqp.ExchangeTopic, nil},
		{ExchangeJobs, amqp.ExchangeDirect, nil},
		{ExchangeDelayed, "x-delayed-message", amqp.Table{"x-delayed-type": amqp.ExchangeDirect}},
		{ExchangeDLX, amqp.ExchangeTopic, nil},
	}
	for _, e := range exchanges {
		if err := ch.ExchangeDeclare(e.name, e.kind, true, false, false, false, e.args); err != nil {
			return fmt.Errorf("declare exchange %s: %w", e.name, err)
		}
	}
	for _, c := range consumers {
		if err := declareQueue(ch, c.Queue, amqp.Table{
			"x-dead-letter-exchange":    ExchangeDLX,
			"x-dead-letter-routing-key": c.Queue,
		}); err != nil {
			return err
		}
		binds := slices.Concat(c.Bindings, []Binding{{Exchange: ExchangeDelayed, Key: RetryKey(c.Queue)}})
		for _, b := range binds {
			if err := ch.QueueBind(c.Queue, b.Key, b.Exchange, false, nil); err != nil {
				return fmt.Errorf("bind %s to %s (%s): %w", c.Queue, b.Exchange, b.Key, err)
			}
		}
		dlq := DeadLetterQueue(c.Queue)
		if err := declareQueue(ch, dlq, nil); err != nil {
			return err
		}
		if err := ch.QueueBind(dlq, c.Queue, ExchangeDLX, false, nil); err != nil {
			return fmt.Errorf("bind %s: %w", dlq, err)
		}
	}
	return nil
}

func declareQueue(ch *amqp.Channel, name string, args amqp.Table) error {
	t := amqp.Table{amqp.QueueTypeArg: amqp.QueueTypeQuorum}
	for k, v := range args {
		t[k] = v
	}
	if _, err := ch.QueueDeclare(name, true, false, false, false, t); err != nil {
		return fmt.Errorf("declare queue %s: %w", name, err)
	}
	return nil
}
