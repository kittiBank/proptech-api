package viewing

import (
	"time"

	"github.com/google/uuid"
)

// Lead is a row of leads.
type Lead struct {
	ID            uuid.UUID `gorm:"primaryKey"`
	ListingID     uuid.UUID
	ListerID      uuid.UUID
	BuyerID       *uuid.UUID
	Name          string
	Phone         *string
	PhoneVerified bool
	Channel       LeadChannel
	Message       *string
	ThreadID      *uuid.UUID
	CreatedAt     time.Time
}

// TableName is the leads table.
func (Lead) TableName() string { return "leads" }
