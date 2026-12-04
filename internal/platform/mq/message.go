// Package mq is the RabbitMQ layer: the JSON message format, the topology (exchanges, queues,
// retry and dead-letter routing), a confirmed publisher and the consumer runner.
//
// Services never publish directly (CODE_RULES §13): they write to the outbox; the worker's relay
// publishes. Direct publishes are only for retries and scheduler ticks (ARCHITECTURE.md → Messaging).
package mq

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
)

// AMQP headers (ARCHITECTURE.md → Message format).
const (
	HeaderRequestID = "x-request-id"
	HeaderAttempt   = "x-attempt"
	HeaderDelay     = "x-delay"
	HeaderLastError = "x-last-error"
)

// Payload is the data of a message. Modules declare one struct per message type in their events.go,
// with camelCase json tags. MessageType is an event `<entity>.<past verb>` or a job `<entity>.<action>`.
type Payload interface {
	MessageType() string
}

// Message is the lean JSON body of every message: id, type, occurredAt, data.
type Message struct {
	ID         uuid.UUID       `json:"id"`
	Type       string          `json:"type"`
	OccurredAt time.Time       `json:"occurredAt"`
	Data       json.RawMessage `json:"data"`
}

// typePattern: lowercase dot-separated words, at least two (`order.paid`, `order.paid.v2`).
var typePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z0-9_]+)+$`)

// ValidType reports whether typ is a well-formed message type (also used as the routing key).
func ValidType(typ string) bool { return typePattern.MatchString(typ) }

// NewMessage builds the message for p with id and the time it happened (stored in UTC, microseconds).
func NewMessage(id uuid.UUID, occurredAt time.Time, p Payload) (Message, error) {
	typ := p.MessageType()
	if !ValidType(typ) {
		return Message{}, fmt.Errorf("message type %q: want lowercase dot-separated words, e.g. order.paid", typ)
	}
	data, err := json.Marshal(p)
	if err != nil {
		return Message{}, fmt.Errorf("encode %s data: %w", typ, err)
	}
	return Message{ID: id, Type: typ, OccurredAt: occurredAt.UTC().Truncate(time.Microsecond), Data: data}, nil
}

// ParseMessage decodes and checks a message body.
func ParseMessage(body []byte) (Message, error) {
	var m Message
	if err := json.Unmarshal(body, &m); err != nil {
		return Message{}, fmt.Errorf("decode message: %w", err)
	}
	switch {
	case m.ID == uuid.Nil:
		return Message{}, errors.New("message has no id")
	case !ValidType(m.Type):
		return Message{}, fmt.Errorf("message type %q is invalid", m.Type)
	case m.OccurredAt.IsZero():
		return Message{}, errors.New("message has no occurredAt")
	case len(m.Data) == 0:
		return Message{}, errors.New("message has no data")
	}
	return m, nil
}

// Publishing returns the persistent AMQP message for m with headers.
func (m Message) Publishing(headers amqp.Table) (amqp.Publishing, error) {
	body, err := json.Marshal(m)
	if err != nil {
		return amqp.Publishing{}, fmt.Errorf("encode message %s: %w", m.ID, err)
	}
	return amqp.Publishing{
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent,
		MessageId:    m.ID.String(),
		Type:         m.Type,
		Timestamp:    m.OccurredAt,
		Headers:      headers,
		Body:         body,
	}, nil
}
