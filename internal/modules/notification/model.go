package notification

import (
	"time"

	"github.com/google/uuid"
)

// Preference is a row of notification_preferences: one switch that differs from its default.
type Preference struct {
	ID        uuid.UUID `gorm:"primaryKey"`
	UserID    uuid.UUID
	Topic     Topic
	Channel   Channel
	Enabled   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName is the notification_preferences table.
func (Preference) TableName() string { return "notification_preferences" }
