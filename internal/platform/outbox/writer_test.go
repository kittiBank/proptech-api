package outbox

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
)

type viewingRequested struct {
	ViewingID string `json:"viewingId"`
}

func (viewingRequested) MessageType() string { return "viewing.requested" }

func TestWriter_needsTransaction(t *testing.T) {
	w := NewWriter(nil, clock.NewFake(time.Now()))
	ctx := t.Context()

	assert.ErrorIs(t, w.Event(ctx, viewingRequested{}), ErrNoTx)
	assert.ErrorIs(t, w.Job(ctx, viewingRequested{}), ErrNoTx)
	assert.ErrorIs(t, w.Delayed(ctx, viewingRequested{}, time.Hour), ErrNoTx)
}

func TestWriter_delayedNeedsPositiveDelay(t *testing.T) {
	w := NewWriter(nil, clock.NewFake(time.Now()))
	for _, d := range []time.Duration{0, -time.Second, 500 * time.Microsecond} {
		assert.ErrorContains(t, w.Delayed(t.Context(), viewingRequested{}, d), "delay", d.String())
	}
}
