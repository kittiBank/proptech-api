// Package outbox is the transactional outbox (ARCHITECTURE.md → Outbox): services write messages
// in their own transaction (Writer); the worker's Relay publishes them to RabbitMQ; Inbox makes
// consumers idempotent; the cleanup jobs keep both tables small.
package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
)

// ErrNoTx is returned for an outbox write outside a transaction: it must commit with the data it is about.
var ErrNoTx = errors.New("outbox: write must run inside db.TxManager.Do")

// row is one outbox table row.
type row struct {
	ID          uuid.UUID `gorm:"primaryKey"`
	Exchange    string
	RoutingKey  string
	Payload     string `gorm:"type:jsonb"`
	Headers     string `gorm:"type:jsonb"`
	DelayMs     *int64
	CreatedAt   time.Time
	PublishedAt *time.Time
	Attempts    int
	LastError   *string
}

func (row) TableName() string { return "outbox" }

// Writer adds messages to the outbox. Services take it in their constructor and call it inside
// TxManager.Do, next to the data change (CODE_RULES §13).
type Writer struct {
	db    *gorm.DB
	clock clock.Clock
}

// NewWriter returns a Writer on g.
func NewWriter(g *gorm.DB, c clock.Clock) *Writer {
	return &Writer{db: g, clock: c}
}

// Event adds a domain event (proptech.events, routing key = its type) for every interested module.
func (w *Writer) Event(ctx context.Context, p mq.Payload) error {
	return w.add(ctx, mq.ExchangeEvents, p, 0)
}

// Job adds a background job (proptech.jobs, routing key = its name) for its one queue.
func (w *Writer) Job(ctx context.Context, p mq.Payload) error {
	return w.add(ctx, mq.ExchangeJobs, p, 0)
}

// Delayed adds a job that runs after delay (proptech.delayed), e.g. viewing.expire after 24 h.
func (w *Writer) Delayed(ctx context.Context, p mq.Payload, delay time.Duration) error {
	if delay < time.Millisecond {
		return fmt.Errorf("outbox: delay %s must be at least 1ms", delay)
	}
	return w.add(ctx, mq.ExchangeDelayed, p, delay)
}

func (w *Writer) add(ctx context.Context, exchange string, p mq.Payload, delay time.Duration) error {
	if !db.InTx(ctx) {
		return ErrNoTx
	}
	now := w.clock.Now()
	m, err := mq.NewMessage(ids.New(), now, p)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("encode %s: %w", m.Type, err)
	}
	headers := map[string]string{}
	if rid := httpx.RequestID(ctx); rid != "" {
		headers[mq.HeaderRequestID] = rid
	}
	hdr, err := json.Marshal(headers)
	if err != nil {
		return fmt.Errorf("encode headers: %w", err)
	}
	r := row{
		ID:         m.ID,
		Exchange:   exchange,
		RoutingKey: m.Type,
		Payload:    string(payload),
		Headers:    string(hdr),
		CreatedAt:  m.OccurredAt,
	}
	if delay > 0 {
		ms := delay.Milliseconds()
		r.DelayMs = &ms
	}
	if err := db.Conn(ctx, w.db).Create(&r).Error; err != nil {
		return fmt.Errorf("outbox %s: %w", m.Type, err)
	}
	return nil
}
