// Package viewing owns leads (people who contacted a lister). Viewing requests, availability and
// project viewings (BE-21) and the seller's lead list (BE-18) build on it.
package viewing

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
)

// Leads stores leads (LeadRepository).
type Leads interface {
	Add(ctx context.Context, l *Lead) error
	SentBy(ctx context.Context, buyerID uuid.UUID) ([]Lead, error)
	Erase(ctx context.Context, userID uuid.UUID, placeholder string) error
}

// LeadService records leads.
type LeadService struct {
	repo Leads
	clk  clock.Clock
}

// NewLeadService wires the service.
func NewLeadService(repo Leads, clk clock.Clock) *LeadService {
	return &LeadService{repo: repo, clk: clk}
}

// Enquiry is a checked enquiry form. BuyerID is nil for guests.
type Enquiry struct {
	ListingID, ListerID  uuid.UUID
	BuyerID              *uuid.UUID
	Name, Phone, Message string
	PhoneVerified        bool
}

// AddEnquiry saves the form as a lead for the lister.
func (s *LeadService) AddEnquiry(ctx context.Context, e Enquiry) (*Lead, error) {
	l := &Lead{
		ID: ids.New(), ListingID: e.ListingID, ListerID: e.ListerID, BuyerID: e.BuyerID, Name: e.Name,
		Phone: &e.Phone, PhoneVerified: e.PhoneVerified, Channel: LeadForm, Message: &e.Message, CreatedAt: s.clk.Now().UTC(),
	}
	if err := s.repo.Add(ctx, l); err != nil {
		return nil, err
	}
	return l, nil
}

// DataName is the export file name (identity.DataOwner).
func (s *LeadService) DataName() string { return "enquiries" }

type sentLead struct {
	ListingID uuid.UUID   `json:"listingId"`
	Channel   LeadChannel `json:"channel"`
	Name      string      `json:"name"`
	Phone     *string     `json:"phone"`
	Message   *string     `json:"message"`
	CreatedAt time.Time   `json:"createdAt"`
}

// ExportUserData returns what the user sent. Leads they received hold other people's data, so they stay out.
func (s *LeadService) ExportUserData(ctx context.Context, userID uuid.UUID) (any, error) {
	ls, err := s.repo.SentBy(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]sentLead, len(ls))
	for i, l := range ls {
		out[i] = sentLead{l.ListingID, l.Channel, l.Name, l.Phone, l.Message, l.CreatedAt}
	}
	return out, nil
}

// EraseUserData removes the user from the leads they sent and received.
func (s *LeadService) EraseUserData(ctx context.Context, userID uuid.UUID) error {
	return s.repo.Erase(ctx, userID, "ผู้ใช้ที่ลบบัญชี")
}
