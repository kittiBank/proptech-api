// Package mock is the fake SMS provider: messages go to the dev outbox (GET /v1/dev/outbox).
package mock

import (
	"context"

	"github.com/kittiBank/proptech-api/internal/integrations"
	"github.com/kittiBank/proptech-api/internal/integrations/devoutbox"
)

// TestCode is the OTP that always works while SMS is mocked (once a code was requested).
const TestCode = "000000"

// Outbox records what was "sent" (devoutbox.Store).
type Outbox interface {
	Record(ctx context.Context, ch devoutbox.Channel, to, body string) error
}

// Sender is the mock adapter.
type Sender struct{ outbox Outbox }

// New returns a Sender that records to outbox.
func New(outbox Outbox) *Sender { return &Sender{outbox: outbox} }

// Send records the message instead of sending it.
func (s *Sender) Send(ctx context.Context, to, text string) error {
	integrations.MarkMock(ctx)
	return s.outbox.Record(ctx, devoutbox.SMS, to, text)
}
