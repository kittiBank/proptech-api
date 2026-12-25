package identity

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/modules/notification"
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
	AvatarURL     *string   `json:"avatarUrl,omitempty"`
	Linked        LinkedDTO `json:"linked"`
	// PasswordChangedAt is left out for accounts without a password.
	PasswordChangedAt *time.Time          `json:"passwordChangedAt,omitempty"`
	Devices           []DeviceDTO         `json:"devices"`
	Notifications     notification.Matrix `json:"notifications"`
	MarketingOptIn    bool                `json:"marketingOptIn"`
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

// unknownDevice is shown when the browser was not recognised at sign-in.
const unknownDevice = "เบราว์เซอร์"

// deviceIDLen shortens session ids for the API; the full id is the Redis key.
const deviceIDLen = 16

// Profile builds the account page data; sessionID marks the current device.
func (s *Service) Profile(ctx context.Context, userID uuid.UUID, sessionID string) (*ProfileDTO, error) {
	u, err := s.active(ctx, userID)
	if err != nil {
		return nil, err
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
	if d.Notifications, err = s.prefs.Preferences(ctx, userID); err != nil {
		return nil, err
	}
	if u.AvatarKey != nil {
		link := s.files.PublicObjectURL(s.cfg.AvatarBucket, *u.AvatarKey)
		d.AvatarURL = &link
	}
	return &d, nil
}

func toProfileDTO(u *User, accs []OAuthAccount, sessions []session.Session, sessionID string) ProfileDTO {
	d := ProfileDTO{
		FirstName: u.FirstName, LastName: u.LastName, Email: u.Email, EmailVerified: u.EmailVerifiedAt != nil,
		Phone: u.Phone, PhoneVerified: u.PhoneVerifiedAt != nil, LineID: u.LineID, Language: u.Language,
		Devices: make([]DeviceDTO, 0, len(sessions)), MarketingOptIn: u.MarketingOptIn,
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
		name := x.Device
		if name == "" {
			name = unknownDevice
		}
		d.Devices = append(d.Devices, DeviceDTO{
			ID: x.ID[:min(len(x.ID), deviceIDLen)], Name: name, Current: x.ID == sessionID, LastActiveAt: x.LastSeenAt,
		})
	}
	return d
}
