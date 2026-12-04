package outbox

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
)

// Publisher sends one message and waits for the broker's confirm (mq.Publisher).
type Publisher interface {
	Publish(ctx context.Context, exchange, key string, msg amqp.Publishing) error
}

// RelayConfig tunes the relay.
type RelayConfig struct {
	// Interval is the wait between polls when the outbox is empty.
	Interval time.Duration
	// BatchSize is how many rows one poll locks and publishes.
	BatchSize int
}

// Relay publishes unsent outbox rows to RabbitMQ, oldest first. Several workers can run it:
// rows are locked with FOR UPDATE SKIP LOCKED, so each row goes to one relay at a time.
//
// Delivery is at-least-once: a crash after the publish but before the commit sends the row again
// (consumers are idempotent). Order is best effort (retries reorder anyway).
type Relay struct {
	db    *gorm.DB
	tx    *db.TxManager
	pub   Publisher
	clock clock.Clock
	cfg   RelayConfig
	log   *slog.Logger
}

// NewRelay returns a Relay that reads from g and publishes with pub.
func NewRelay(g *gorm.DB, pub Publisher, c clock.Clock, cfg RelayConfig, log *slog.Logger) *Relay {
	return &Relay{db: g, tx: db.NewTxManager(g), pub: pub, clock: c, cfg: cfg, log: log}
}

// Run relays until ctx is cancelled. A full batch is followed by the next one at once; otherwise it
// waits Interval. Errors (RabbitMQ or Postgres down) are logged and retried on the next poll:
// rows wait in the table, nothing is lost.
func (r *Relay) Run(ctx context.Context) error {
	t := time.NewTicker(r.cfg.Interval)
	defer t.Stop()
	for {
		n, err := r.RelayOnce(ctx)
		if err != nil && ctx.Err() == nil {
			r.log.WarnContext(ctx, "outbox relay failed", "error", err)
		}
		if n == r.cfg.BatchSize && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// RelayOnce publishes up to BatchSize unsent rows and marks them sent. It returns how many were
// published. It stops at the first failed publish and records the error on that row.
func (r *Relay) RelayOnce(ctx context.Context) (int, error) {
	var published int
	var pubErr error
	err := r.tx.Do(ctx, func(ctx context.Context) error {
		var rows []row
		if err := db.Conn(ctx, r.db).Raw(
			`SELECT * FROM outbox WHERE published_at IS NULL ORDER BY created_at, id LIMIT ? FOR UPDATE SKIP LOCKED`,
			r.cfg.BatchSize,
		).Scan(&rows).Error; err != nil {
			return fmt.Errorf("lock outbox rows: %w", err)
		}
		sent := make([]uuid.UUID, 0, len(rows))
		for _, row := range rows {
			if err := r.publish(ctx, row); err != nil {
				pubErr = fmt.Errorf("publish outbox %s (%s): %w", row.ID, row.RoutingKey, err)
				msg := err.Error()
				if err := db.Conn(ctx, r.db).Model(&row).
					Updates(map[string]any{"attempts": gorm.Expr("attempts + 1"), "last_error": msg}).Error; err != nil {
					return fmt.Errorf("record outbox error: %w", err)
				}
				break
			}
			sent = append(sent, row.ID)
		}
		if len(sent) > 0 {
			if err := db.Conn(ctx, r.db).Model(&row{}).Where("id IN ?", sent).
				Update("published_at", r.clock.Now()).Error; err != nil {
				return fmt.Errorf("mark outbox rows sent: %w", err)
			}
		}
		published = len(sent)
		return nil
	})
	if err != nil {
		return 0, err
	}
	if published > 0 {
		r.log.DebugContext(ctx, "outbox relayed", "count", published)
	}
	return published, pubErr
}

func (r *Relay) publish(ctx context.Context, row row) error {
	m, err := mq.ParseMessage([]byte(row.Payload))
	if err != nil {
		return err
	}
	headers := amqp.Table{}
	var h map[string]string
	if err := json.Unmarshal([]byte(row.Headers), &h); err != nil {
		return fmt.Errorf("decode headers: %w", err)
	}
	for k, v := range h {
		headers[k] = v
	}
	if row.DelayMs != nil {
		headers[mq.HeaderDelay] = *row.DelayMs
	}
	pub, err := m.Publishing(headers)
	if err != nil {
		return err
	}
	return r.pub.Publish(ctx, row.Exchange, row.RoutingKey, pub)
}
