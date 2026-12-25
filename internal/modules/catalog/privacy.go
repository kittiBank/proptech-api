package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/modules/identity"
	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
)

// UserListings handles a user's listings when they leave. It runs in the worker, in the consumer's
// transaction.
type UserListings struct {
	repo Repo
	clk  clock.Clock
}

// NewUserListings wires it.
func NewUserListings(repo Repo, clk clock.Clock) *UserListings {
	return &UserListings{repo: repo, clk: clk}
}

// Consumers lists the events the catalog reacts to.
func (u *UserListings) Consumers() []mq.Consumer {
	return []mq.Consumer{mq.EventConsumer("catalog.events", []string{identity.UserDeleted{}.MessageType()}, u.handleUserDeleted)}
}

// handleUserDeleted takes the user's listings down. Safe to run twice.
func (u *UserListings) handleUserDeleted(ctx context.Context, msg mq.Message) error {
	var in identity.UserDeleted
	if err := json.Unmarshal(msg.Data, &in); err != nil {
		return fmt.Errorf("decode %s: %w", msg.Type, err)
	}
	_, err := u.repo.CloseUserListings(ctx, in.UserID, u.clk.Now().UTC())
	return err
}

// DataName is the export file name (identity.DataOwner).
func (u *UserListings) DataName() string { return "listings" }

type listingExport struct {
	Code        string        `json:"code"`
	Slug        string        `json:"slug"`
	Status      ListingStatus `json:"status"`
	Deal        Deal          `json:"deal"`
	SalePrice   *float64      `json:"salePrice"`
	RentPrice   *float64      `json:"rentPrice"`
	Type        PropertyType  `json:"type"`
	Title       string        `json:"title"`
	Description string        `json:"description"`
	Address     string        `json:"address"`
	HouseNo     *string       `json:"houseNo"`
	CreatedAt   time.Time     `json:"createdAt"`
	PublishedAt *time.Time    `json:"publishedAt"`
	ClosedAt    *time.Time    `json:"closedAt"`
}

// ExportUserData returns the listings the user posted.
func (u *UserListings) ExportUserData(ctx context.Context, userID uuid.UUID) (any, error) {
	ls, err := u.repo.UserListings(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]listingExport, len(ls))
	for i := range ls {
		l := &ls[i]
		out[i] = listingExport{
			l.Code, l.Slug, l.Status, l.Deal, bahtPtr(l.SalePrice), bahtPtr(l.RentPrice), l.Type, l.Title, l.Description,
			l.Address, l.HouseNo, l.CreatedAt, l.PublishedAt, l.ClosedAt,
		}
	}
	return out, nil
}

// EraseUserData hides the user's listings and removes their texts, address and photos.
func (u *UserListings) EraseUserData(ctx context.Context, userID uuid.UUID) error {
	if _, err := u.repo.CloseUserListings(ctx, userID, u.clk.Now().UTC()); err != nil {
		return err
	}
	return u.repo.EraseUserListings(ctx, userID)
}
