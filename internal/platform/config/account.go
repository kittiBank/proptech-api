package config

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/kittiBank/proptech-api/internal/platform/ratelimit"
)

// Account holds the account page rules: photo, phone OTP, data export and deletion.
type Account struct {
	// AvatarMaxBytes caps the decoded profile photo (the FE says 5 MB).
	AvatarMaxBytes int64         `env:"AVATAR_MAX_BYTES" envDefault:"5242880"`
	OTPTTL         time.Duration `env:"OTP_TTL" envDefault:"5m"`
	OTPMaxTries    int           `env:"OTP_MAX_TRIES" envDefault:"5"`
	// OTPSendLimit texts per user, and per phone number, per OTPSendWindow.
	OTPSendLimit  int           `env:"OTP_SEND_LIMIT" envDefault:"3"`
	OTPSendWindow time.Duration `env:"OTP_SEND_WINDOW" envDefault:"15m"`
	// ExportLimit data exports per user per ExportWindow.
	ExportLimit  int           `env:"EXPORT_LIMIT" envDefault:"3"`
	ExportWindow time.Duration `env:"EXPORT_WINDOW" envDefault:"24h"`
	// ExportLinkTTL is how long the emailed download link works; then the file is deleted (worker).
	ExportLinkTTL time.Duration `env:"EXPORT_LINK_TTL" envDefault:"72h"`
	// DeleteGraceDays after closing an account its personal data is removed (worker).
	DeleteGraceDays int    `env:"DELETE_GRACE_DAYS" envDefault:"30"`
	DeleteSweepCron string `env:"DELETE_SWEEP_CRON" envDefault:"0 4 * * *"`
}

// OTPSendRule and ExportRule are the rate limits (names are set by the identity service).
func (a Account) OTPSendRule() ratelimit.Rule {
	return ratelimit.Rule{Limit: a.OTPSendLimit, Window: a.OTPSendWindow}
}

// ExportRule limits data export requests.
func (a Account) ExportRule() ratelimit.Rule {
	return ratelimit.Rule{Limit: a.ExportLimit, Window: a.ExportWindow}
}

// ProfileBodyBytes is the body limit of PATCH /me/profile: the photo as base64 next to a normal body.
func (a Account) ProfileBodyBytes(normal int64) int64 { return a.AvatarMaxBytes/3*4 + 4 + normal }

func (a Account) validate() error {
	var errs []error
	if a.AvatarMaxBytes < 1 {
		errs = append(errs, errors.New("ACCOUNT_AVATAR_MAX_BYTES must be >= 1"))
	}
	if a.OTPTTL < time.Second || a.OTPMaxTries < 1 {
		errs = append(errs, errors.New("ACCOUNT_OTP_TTL must be >= 1s and ACCOUNT_OTP_MAX_TRIES >= 1"))
	}
	if a.OTPSendLimit < 1 || a.OTPSendWindow < time.Second {
		errs = append(errs, errors.New("ACCOUNT_OTP_SEND_LIMIT must be >= 1 and ACCOUNT_OTP_SEND_WINDOW >= 1s"))
	}
	if a.ExportLimit < 1 || a.ExportWindow < time.Second {
		errs = append(errs, errors.New("ACCOUNT_EXPORT_LIMIT must be >= 1 and ACCOUNT_EXPORT_WINDOW >= 1s"))
	}
	if a.ExportLinkTTL < time.Minute || a.ExportLinkTTL > 7*24*time.Hour {
		errs = append(errs, errors.New("ACCOUNT_EXPORT_LINK_TTL must be between 1m and 168h"))
	}
	if a.DeleteGraceDays < 1 {
		errs = append(errs, errors.New("ACCOUNT_DELETE_GRACE_DAYS must be >= 1"))
	}
	return errors.Join(errs...)
}

// Notification holds the channels that are on by default for each topic (email, line, web).
type Notification struct {
	SavedSearch   []string `env:"SAVED_SEARCH" envDefault:"email,line,web"`
	PriceDrop     []string `env:"PRICE_DROP" envDefault:"email,line,web"`
	Message       []string `env:"MESSAGE" envDefault:"email,web"`
	ListingClosed []string `env:"LISTING_CLOSED" envDefault:"web"`
	NewProject    []string `env:"NEW_PROJECT" envDefault:"web"`
}

func (n Notification) validate() error {
	var errs []error
	for name, cs := range map[string][]string{
		"SAVED_SEARCH": n.SavedSearch, "PRICE_DROP": n.PriceDrop, "MESSAGE": n.Message,
		"LISTING_CLOSED": n.ListingClosed, "NEW_PROJECT": n.NewProject,
	} {
		for _, c := range cs {
			if !slices.Contains([]string{"email", "line", "web"}, c) {
				errs = append(errs, fmt.Errorf("NOTIFICATION_DEFAULT_%s: want a list of email, line, web", name))
			}
		}
	}
	return errors.Join(errs...)
}
