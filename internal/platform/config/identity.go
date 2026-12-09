package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/kittiBank/proptech-api/internal/platform/password"
	"github.com/kittiBank/proptech-api/internal/platform/ratelimit"
	"github.com/kittiBank/proptech-api/internal/platform/session"
)

// Session holds the site session cookie and lifetimes.
type Session struct {
	CookieName string `env:"COOKIE_NAME" envDefault:"ph_session"`
	// CookieDomain is empty for a host-only cookie (local); set a parent domain to share it with subdomains.
	CookieDomain string `env:"COOKIE_DOMAIN"`
	// CookieSecure must be true outside local plain-HTTP development.
	CookieSecure    bool          `env:"COOKIE_SECURE" envDefault:"true"`
	IdleTTL         time.Duration `env:"IDLE_TTL" envDefault:"12h"`
	RememberIdleTTL time.Duration `env:"REMEMBER_IDLE_TTL" envDefault:"720h"`
	MaxLifetime     time.Duration `env:"MAX_LIFETIME" envDefault:"2160h"`
}

// Store returns the session store config for site users.
func (s Session) Store() session.Config {
	return session.Config{Prefix: "sess", IdleTTL: s.IdleTTL, RememberIdleTTL: s.RememberIdleTTL, MaxLifetime: s.MaxLifetime}
}

// Cookies returns the cookie settings.
func (s Session) Cookies() session.Cookies {
	return session.Cookies{Name: s.CookieName, Domain: s.CookieDomain, Secure: s.CookieSecure}
}

// Password holds the argon2id cost (OWASP minimum: 19 MiB, 2 iterations, 1 lane).
type Password struct {
	MemoryKiB   uint32 `env:"MEMORY_KIB" envDefault:"19456"`
	Iterations  uint32 `env:"ITERATIONS" envDefault:"2"`
	Parallelism uint8  `env:"PARALLELISM" envDefault:"1"`
}

// Params returns the hasher parameters.
func (p Password) Params() password.Params {
	return password.Params{MemoryKiB: p.MemoryKiB, Iterations: p.Iterations, Parallelism: p.Parallelism}
}

// Auth holds the sign-in limits and emailed link lifetimes.
type Auth struct {
	// IPLimit public auth writes (register, login, verify, forgot, reset) per IP per IPWindow.
	IPLimit  int           `env:"IP_LIMIT" envDefault:"20"`
	IPWindow time.Duration `env:"IP_WINDOW" envDefault:"1m"`
	// LoginEmailLimit failed logins per email per LoginEmailWindow, then 429 until the window ends.
	LoginEmailLimit  int           `env:"LOGIN_EMAIL_LIMIT" envDefault:"5"`
	LoginEmailWindow time.Duration `env:"LOGIN_EMAIL_WINDOW" envDefault:"15m"`
	// EmailSendLimit verification/reset emails per account per EmailSendWindow.
	EmailSendLimit  int           `env:"EMAIL_SEND_LIMIT" envDefault:"3"`
	EmailSendWindow time.Duration `env:"EMAIL_SEND_WINDOW" envDefault:"15m"`
	VerifyTokenTTL  time.Duration `env:"VERIFY_TOKEN_TTL" envDefault:"48h"`
	ResetTokenTTL   time.Duration `env:"RESET_TOKEN_TTL" envDefault:"1h"`
}

// Rules returns the rate limit rules (names are set by the identity service).
func (a Auth) Rules() (ip, loginEmail, emailSend ratelimit.Rule) {
	return ratelimit.Rule{Limit: a.IPLimit, Window: a.IPWindow},
		ratelimit.Rule{Limit: a.LoginEmailLimit, Window: a.LoginEmailWindow},
		ratelimit.Rule{Limit: a.EmailSendLimit, Window: a.EmailSendWindow}
}

// Legal holds the document versions recorded with each consent.
type Legal struct {
	TermsVersion   string `env:"TERMS_VERSION" envDefault:"2026-11"`
	PrivacyVersion string `env:"PRIVACY_VERSION" envDefault:"2026-11"`
}

func (s Session) validate(e Env) error {
	errs := []error{s.Store().Validate()}
	if s.CookieName == "" || !validCookieName(s.CookieName) {
		errs = append(errs, errors.New("SESSION_COOKIE_NAME must be a valid cookie name"))
	}
	if !s.CookieSecure && e == EnvProduction {
		errs = append(errs, errors.New("SESSION_COOKIE_SECURE must be true in production"))
	}
	return errors.Join(errs...)
}

// validCookieName reports whether name is an RFC 6265 token (http.Cookie would drop it otherwise).
func validCookieName(name string) bool {
	for _, r := range name {
		if r <= ' ' || r >= 0x7f || strings.ContainsRune("()<>@,;:\\\"/[]?={}", r) {
			return false
		}
	}
	return true
}

func (a Auth) validate() error {
	var errs []error
	for name, r := range map[string]struct {
		n int
		w time.Duration
	}{
		"AUTH_IP":          {a.IPLimit, a.IPWindow},
		"AUTH_LOGIN_EMAIL": {a.LoginEmailLimit, a.LoginEmailWindow},
		"AUTH_EMAIL_SEND":  {a.EmailSendLimit, a.EmailSendWindow},
	} {
		if r.n < 1 || r.w < time.Second {
			errs = append(errs, fmt.Errorf("%s_LIMIT must be >= 1 and %s_WINDOW >= 1s", name, name))
		}
	}
	if a.VerifyTokenTTL < time.Minute || a.ResetTokenTTL < time.Minute {
		errs = append(errs, errors.New("AUTH_VERIFY_TOKEN_TTL and AUTH_RESET_TOKEN_TTL must be >= 1m"))
	}
	return errors.Join(errs...)
}

func validateWebURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("WEB_URL must be an http(s):// URL, e.g. http://localhost:3000")
	}
	return nil
}
