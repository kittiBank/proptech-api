package viewing

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
)

type fakeLeads struct {
	rows   []Lead
	erased uuid.UUID
}

func (f *fakeLeads) Add(_ context.Context, l *Lead) error { f.rows = append(f.rows, *l); return nil }

func (f *fakeLeads) SentBy(_ context.Context, id uuid.UUID) ([]Lead, error) {
	var out []Lead
	for _, l := range f.rows {
		if l.BuyerID != nil && *l.BuyerID == id {
			out = append(out, l)
		}
	}
	return out, nil
}

func (f *fakeLeads) Erase(_ context.Context, id uuid.UUID, _ string) error { f.erased = id; return nil }

func TestLeadService(t *testing.T) {
	now := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	repo := &fakeLeads{}
	s := NewLeadService(repo, clock.NewFake(now))
	buyer, lister := uuid.New(), uuid.New()

	l, err := s.AddEnquiry(t.Context(), Enquiry{ListingID: uuid.New(), ListerID: lister, BuyerID: &buyer, Name: "นก", Phone: "0812345678", Message: "ว่างไหม"})
	require.NoError(t, err)
	assert.Equal(t, LeadForm, l.Channel)
	assert.Equal(t, now, l.CreatedAt)
	_, err = s.AddEnquiry(t.Context(), Enquiry{ListingID: uuid.New(), ListerID: buyer, Name: "คนอื่น", Phone: "0899999999", Message: "สนใจ"})
	require.NoError(t, err)

	v, err := s.ExportUserData(t.Context(), buyer)
	require.NoError(t, err)
	b, err := json.Marshal(v)
	require.NoError(t, err)
	assert.Contains(t, string(b), "ว่างไหม")
	assert.NotContains(t, string(b), "คนอื่น", "never someone else's contact details")

	require.NoError(t, s.EraseUserData(t.Context(), buyer))
	assert.Equal(t, buyer, repo.erased)
}
