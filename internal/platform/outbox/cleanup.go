package outbox

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
)

// CleanupOutbox is the job that deletes sent outbox rows older than the retention.
type CleanupOutbox struct{}

// MessageType is the job name.
func (CleanupOutbox) MessageType() string { return "outbox.cleanup" }

// CleanupProcessed is the job that deletes processed_messages rows older than the retention.
type CleanupProcessed struct{}

// MessageType is the job name.
func (CleanupProcessed) MessageType() string { return "processed_messages.cleanup" }

// cleanupBatch bounds one DELETE, so it never holds many row locks at once.
const cleanupBatch = 5000

// Cleaner deletes old rows from the outbox and processed_messages.
type Cleaner struct {
	db    *gorm.DB
	clock clock.Clock
	// outboxRetention keeps sent outbox rows this long (debugging, replay).
	outboxRetention time.Duration
	// processedRetention must be far longer than the retry backoff, or a late duplicate is handled twice.
	processedRetention time.Duration
}

// NewCleaner returns a Cleaner with the two retention periods.
func NewCleaner(g *gorm.DB, c clock.Clock, outboxRetention, processedRetention time.Duration) *Cleaner {
	return &Cleaner{db: g, clock: c, outboxRetention: outboxRetention, processedRetention: processedRetention}
}

// Consumers returns the job consumers for both cleanup jobs; the scheduler sends the jobs.
func (c *Cleaner) Consumers() []mq.Consumer {
	return []mq.Consumer{
		mq.JobConsumer(CleanupOutbox{}.MessageType(), func(ctx context.Context, _ mq.Message) error {
			_, err := c.CleanOutbox(ctx)
			return err
		}),
		mq.JobConsumer(CleanupProcessed{}.MessageType(), func(ctx context.Context, _ mq.Message) error {
			_, err := c.CleanProcessed(ctx)
			return err
		}),
	}
}

// CleanOutbox deletes sent rows older than the outbox retention; unsent rows are never deleted.
func (c *Cleaner) CleanOutbox(ctx context.Context) (int64, error) {
	return c.deleteOld(ctx, "outbox", c.outboxRetention,
		`DELETE FROM outbox WHERE id IN (SELECT id FROM outbox WHERE published_at < ? LIMIT ?)`)
}

// CleanProcessed deletes processed_messages rows older than their retention.
func (c *Cleaner) CleanProcessed(ctx context.Context) (int64, error) {
	return c.deleteOld(ctx, "processed_messages", c.processedRetention,
		`DELETE FROM processed_messages WHERE (consumer, message_id) IN
		   (SELECT consumer, message_id FROM processed_messages WHERE processed_at < ? LIMIT ?)`)
}

// deleteOld runs query (args: cutoff time, batch size) until a batch deletes fewer than cleanupBatch rows.
func (c *Cleaner) deleteOld(ctx context.Context, table string, keep time.Duration, query string) (int64, error) {
	before := c.clock.Now().Add(-keep)
	var total int64
	for {
		res := db.Conn(ctx, c.db).Exec(query, before, cleanupBatch)
		if res.Error != nil {
			return total, fmt.Errorf("clean %s: %w", table, res.Error)
		}
		total += res.RowsAffected
		if res.RowsAffected < cleanupBatch {
			break
		}
	}
	logger.From(ctx).InfoContext(ctx, "old rows deleted", "table", table, "count", total, "older_than", before)
	return total, nil
}
