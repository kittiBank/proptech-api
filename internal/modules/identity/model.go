package identity

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/platform/db"
)

// JSONB is a nullable jsonb column read and written as raw JSON.
type JSONB json.RawMessage

// Value writes NULL for empty, else the JSON text.
func (j JSONB) Value() (driver.Value, error) {
	if len(j) == 0 {
		return nil, nil
	}
	return string(j), nil
}

// Scan reads a jsonb column.
func (j *JSONB) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*j = nil
	case []byte:
		*j = append((*j)[:0], v...)
	case string:
		*j = JSONB(v)
	default:
		return errors.New("identity: jsonb: unexpected type")
	}
	return nil
}

// User is a row of users.
type User struct {
	ID                uuid.UUID `gorm:"primaryKey"`
	Email             string
	EmailVerifiedAt   *time.Time
	PasswordHash      *string
	PasswordChangedAt *time.Time
	FirstName         string
	LastName          string
	Phone             *string
	PhoneVerifiedAt   *time.Time
	LineID            *string
	Language          string
	AvatarKey         *string
	AccountType       *AccountType
	OnboardedAt       *time.Time
	Preferences       JSONB `gorm:"type:jsonb"`
	MarketingOptIn    bool
	Status            UserStatus
	JoinedVia         JoinedVia
	LastLoginAt       *time.Time
	DeletedAt         *time.Time
	// AnonymisedAt is when a closed account lost its personal data.
	AnonymisedAt *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// TableName is the users table.
func (User) TableName() string { return "users" }

// Active reports whether the user may be signed in.
func (u *User) Active() bool { return u.DeletedAt == nil && u.Status == StatusActive }

// AuthToken is a row of auth_tokens: a single-use emailed token, stored as its hash.
type AuthToken struct {
	ID        uuid.UUID `gorm:"primaryKey"`
	UserID    uuid.UUID
	Purpose   TokenPurpose
	TokenHash string
	ExpiresAt time.Time
	UsedAt    *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName is the auth_tokens table.
func (AuthToken) TableName() string { return "auth_tokens" }

// OAuthAccount is a row of oauth_accounts: a Google or LINE account that signs in to a user.
type OAuthAccount struct {
	ID             uuid.UUID `gorm:"primaryKey"`
	UserID         uuid.UUID
	Provider       oauth.Provider
	ProviderUserID string
	Email          *string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// TableName is the oauth_accounts table.
func (OAuthAccount) TableName() string { return "oauth_accounts" }

// AgentProfile is a row of agent_profiles: an agent's public page.
type AgentProfile struct {
	ID              uuid.UUID `gorm:"primaryKey"`
	UserID          uuid.UUID
	Slug            string
	Company         *string
	TeamSize        *int
	About           string
	YearsExperience int
	Languages       db.TextArray
	WorkingHours    string
	ResponseMinutes int
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// TableName is the agent_profiles table.
func (AgentProfile) TableName() string { return "agent_profiles" }

// DataExport is a row of data_exports: one PDPA copy of a user's data.
type DataExport struct {
	ID        uuid.UUID `gorm:"primaryKey"`
	UserID    uuid.UUID
	Status    ExportStatus
	ObjectKey *string
	ExpiresAt *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName is the data_exports table.
func (DataExport) TableName() string { return "data_exports" }

// UserConsent is a row of user_consents (append-only).
type UserConsent struct {
	ID        uuid.UUID `gorm:"primaryKey"`
	UserID    uuid.UUID
	Kind      ConsentKind
	Version   string
	Granted   bool
	CreatedAt time.Time
}

// TableName is the user_consents table.
func (UserConsent) TableName() string { return "user_consents" }
