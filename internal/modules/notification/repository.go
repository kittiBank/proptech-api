package notification

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
)

// Repository reads and writes the notification tables, in the caller's transaction when there is one.
type Repository struct{ db *gorm.DB }

// NewRepository returns a Repository on g.
func NewRepository(g *gorm.DB) *Repository { return &Repository{db: g} }

// Overrides returns the user's switches that differ from the defaults.
func (r *Repository) Overrides(ctx context.Context, userID uuid.UUID) ([]Preference, error) {
	var ps []Preference
	if err := db.Conn(ctx, r.db).Where("user_id = ?", userID).Find(&ps).Error; err != nil {
		return nil, fmt.Errorf("list notification preferences: %w", err)
	}
	return ps, nil
}

// SetOverride stores one switch.
func (r *Repository) SetOverride(ctx context.Context, p Preference) error {
	p.ID = ids.New()
	err := db.Conn(ctx, r.db).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "topic"}, {Name: "channel"}},
		DoUpdates: clause.AssignmentColumns([]string{"enabled"}),
	}).Create(&p).Error
	if err != nil {
		return fmt.Errorf("save notification preference: %w", err)
	}
	return nil
}

// ClearOverride puts one switch back to its default.
func (r *Repository) ClearOverride(ctx context.Context, userID uuid.UUID, t Topic, c Channel) error {
	err := db.Conn(ctx, r.db).Where("user_id = ? AND topic = ? AND channel = ?", userID, t, c).Delete(&Preference{}).Error
	if err != nil {
		return fmt.Errorf("clear notification preference: %w", err)
	}
	return nil
}

// DeleteUser removes everything stored for the user.
func (r *Repository) DeleteUser(ctx context.Context, userID uuid.UUID) error {
	if err := db.Conn(ctx, r.db).Where("user_id = ?", userID).Delete(&Preference{}).Error; err != nil {
		return fmt.Errorf("delete notification preferences: %w", err)
	}
	return nil
}
