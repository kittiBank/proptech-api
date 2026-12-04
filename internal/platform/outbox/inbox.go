package outbox

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/db"
)

// Inbox implements mq.Processor with the processed_messages table.
type Inbox struct {
	db    *gorm.DB
	tx    *db.TxManager
	clock clock.Clock
}

// NewInbox returns an Inbox on g.
func NewInbox(g *gorm.DB, c clock.Clock) *Inbox {
	return &Inbox{db: g, tx: db.NewTxManager(g), clock: c}
}

// Process records (consumer, id) and runs fn in the same transaction, so the handler's writes and
// outbox messages commit together with the record. A message already recorded is skipped (false).
// Two deliveries of one message at the same time: the second insert waits for the first
// transaction, then skips.
func (i *Inbox) Process(ctx context.Context, consumer string, id uuid.UUID, fn func(ctx context.Context) error) (bool, error) {
	var ran bool
	err := i.tx.Do(ctx, func(ctx context.Context) error {
		res := db.Conn(ctx, i.db).Exec(
			`INSERT INTO processed_messages (consumer, message_id, processed_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
			consumer, id, i.clock.Now(),
		)
		if res.Error != nil {
			return fmt.Errorf("record processed message: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return nil
		}
		ran = true
		return fn(ctx)
	})
	return ran, err
}
