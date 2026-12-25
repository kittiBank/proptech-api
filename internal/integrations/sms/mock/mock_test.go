package mock

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/kittiBank/proptech-api/internal/integrations"
	"github.com/kittiBank/proptech-api/internal/integrations/devoutbox"
)

type fakeOutbox struct {
	ch       devoutbox.Channel
	to, body string
	err      error
}

func (f *fakeOutbox) Record(_ context.Context, ch devoutbox.Channel, to, body string) error {
	f.ch, f.to, f.body = ch, to, body
	return f.err
}

func TestSender(t *testing.T) {
	box := &fakeOutbox{}
	ctx := integrations.WithMockTracking(t.Context())
	assert.NoError(t, New(box).Send(ctx, "0812345678", "code 123456"))
	assert.Equal(t, fakeOutbox{ch: devoutbox.SMS, to: "0812345678", body: "code 123456"}, *box)
	assert.True(t, integrations.UsedMock(ctx))

	box.err = errors.New("redis down")
	assert.Error(t, New(box).Send(ctx, "0812345678", "x"))
}
