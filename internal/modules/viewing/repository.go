package viewing

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/internal/platform/db"
)

// LeadRepository reads and writes leads, in the caller's transaction when there is one.
type LeadRepository struct{ db *gorm.DB }

// NewLeadRepository returns a LeadRepository on g.
func NewLeadRepository(g *gorm.DB) *LeadRepository { return &LeadRepository{db: g} }

// Add inserts l.
func (r *LeadRepository) Add(ctx context.Context, l *Lead) error {
	if err := db.Conn(ctx, r.db).Create(l).Error; err != nil {
		return fmt.Errorf("add lead: %w", err)
	}
	return nil
}

// SentBy returns the leads the user made while signed in, oldest first.
func (r *LeadRepository) SentBy(ctx context.Context, buyerID uuid.UUID) ([]Lead, error) {
	var ls []Lead
	if err := db.Conn(ctx, r.db).Where("buyer_id = ?", buyerID).Order("created_at, id").Find(&ls).Error; err != nil {
		return nil, fmt.Errorf("list sent leads: %w", err)
	}
	return ls, nil
}

// Erase anonymises the leads the user sent and deletes the ones they received (other people's contact
// details, kept only for this lister).
func (r *LeadRepository) Erase(ctx context.Context, userID uuid.UUID, placeholder string) error {
	g := db.Conn(ctx, r.db)
	if err := g.Where("lister_id = ?", userID).Delete(&Lead{}).Error; err != nil {
		return fmt.Errorf("delete received leads: %w", err)
	}
	err := g.Model(&Lead{}).Where("buyer_id = ?", userID).Updates(map[string]any{
		"buyer_id": nil, "name": placeholder, "phone": nil, "phone_verified": false, "message": nil,
	}).Error
	if err != nil {
		return fmt.Errorf("anonymise sent leads: %w", err)
	}
	return nil
}
