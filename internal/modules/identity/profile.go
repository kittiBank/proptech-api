package identity

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/session"
)

// ProfileDTO is the FE ProfileDto.
type ProfileDTO struct {
	FirstName     string    `json:"firstName"`
	LastName      string    `json:"lastName"`
	Email         string    `json:"email"`
	EmailVerified bool      `json:"emailVerified"`
	Phone         *string   `json:"phone,omitempty"`
	PhoneVerified bool      `json:"phoneVerified"`
	LineID        *string   `json:"lineId,omitempty"`
	Language      string    `json:"language"`
	Linked        LinkedDTO `json:"linked"`
	// PasswordChangedAt is left out for accounts without a password.
	PasswordChangedAt *time.Time                 `json:"passwordChangedAt,omitempty"`
	Devices           []DeviceDTO                `json:"devices"`
	Notifications     map[string]NotificationDTO `json:"notifications"`
	MarketingOptIn    bool                       `json:"marketingOptIn"`
}

// LinkedDTO is ProfileDto.linked: the Google email, and whether LINE is linked.
type LinkedDTO struct {
	Google *string `json:"google,omitempty"`
	Line   bool    `json:"line"`
}

// DeviceDTO is the FE SignedInDevice.
type DeviceDTO struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Current      bool      `json:"current"`
	LastActiveAt time.Time `json:"lastActiveAt"`
}

// NotificationDTO is one row of the FE NotificationMatrix.
type NotificationDTO struct {
	Email bool `json:"email"`
	Line  bool `json:"line"`
	Web   bool `json:"web"`
}

// deviceName is shown for every session until sessions store the browser (BE-12).
const deviceName = "เบราว์เซอร์"

// deviceIDLen shortens session ids for the API; the full id is the Redis key.
const deviceIDLen = 16

// defaultNotifications are the FE defaults (proptech-web src/mocks/account.ts). Users can't change
// them until notification_preferences exists (BE-27).
func defaultNotifications() map[string]NotificationDTO {
	return map[string]NotificationDTO{
		"saved_search":   {Email: true, Line: true, Web: true},
		"price_drop":     {Email: true, Line: true, Web: true},
		"message":        {Email: true, Web: true},
		"listing_closed": {Web: true},
		"new_project":    {Web: true},
	}
}

// Profile builds the account page data; sessionID marks the current device.
func (s *Service) Profile(ctx context.Context, userID uuid.UUID, sessionID string) (*ProfileDTO, error) {
	u, err := s.Me(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, apperr.Unauthenticated()
	}
	accs, err := s.repo.OAuthAccounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	sessions, err := s.sessions.List(ctx, userID)
	if err != nil {
		return nil, err
	}
	d := toProfileDTO(u, accs, sessions, sessionID)
	return &d, nil
}

func toProfileDTO(u *User, accs []OAuthAccount, sessions []session.Session, sessionID string) ProfileDTO {
	d := ProfileDTO{
		FirstName: u.FirstName, LastName: u.LastName, Email: u.Email, EmailVerified: u.EmailVerifiedAt != nil,
		Phone: u.Phone, PhoneVerified: u.PhoneVerifiedAt != nil, LineID: u.LineID, Language: u.Language,
		Devices: make([]DeviceDTO, 0, len(sessions)), Notifications: defaultNotifications(), MarketingOptIn: u.MarketingOptIn,
	}
	if u.PasswordHash != nil {
		// Never changed since sign-up: the password is as old as the account.
		at := u.CreatedAt
		if u.PasswordChangedAt != nil {
			at = *u.PasswordChangedAt
		}
		d.PasswordChangedAt = &at
	}
	for _, a := range accs {
		switch a.Provider {
		case oauth.Google:
			// The FE reads "linked" from this string, so it must not be empty.
			email := "Google"
			if a.Email != nil {
				email = *a.Email
			}
			d.Linked.Google = &email
		case oauth.LINE:
			d.Linked.Line = true
		}
	}
	for _, x := range sessions {
		d.Devices = append(d.Devices, DeviceDTO{
			ID: x.ID[:min(len(x.ID), deviceIDLen)], Name: deviceName, Current: x.ID == sessionID, LastActiveAt: x.LastSeenAt,
		})
	}
	return d
}
