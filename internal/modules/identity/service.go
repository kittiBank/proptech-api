// Package identity owns customer accounts: sign-up, sign-in, sessions, email verification and
// password reset (BE-10), Google/LINE sign-in and linked accounts (BE-11). The account pages (BE-12) and admins (BE-28) build on it.
package identity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/auth"
	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
	"github.com/kittiBank/proptech-api/internal/platform/mail"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
	"github.com/kittiBank/proptech-api/internal/platform/ratelimit"
	"github.com/kittiBank/proptech-api/internal/platform/session"
)

// Rate limit rule names (Redis key part).
const (
	ruleIP         = "auth_ip"     // every public auth write, per client IP
	ruleLoginEmail = "login_email" // failed logins per email
	ruleEmailSend  = "email_send"  // verification/reset emails per account
)

// Config holds the identity rules (env, see config.Identity).
type Config struct {
	// TermsVersion and PrivacyVersion are recorded with the consent at sign-up.
	TermsVersion   string
	PrivacyVersion string
	// IPLimit bounds public auth writes per IP; LoginEmailLimit failed logins per email;
	// EmailSendLimit verification/reset emails per account. Names are set by NewService.
	IPLimit         ratelimit.Rule
	LoginEmailLimit ratelimit.Rule
	EmailSendLimit  ratelimit.Rule
	// VerifyTokenTTL and ResetTokenTTL are how long emailed links work (worker).
	VerifyTokenTTL time.Duration
	ResetTokenTTL  time.Duration
	// WebURL is the site the emailed links open (worker).
	WebURL string
}

// Repo is what the service needs from the identity tables (Repository in production).
type Repo interface {
	CreateUser(ctx context.Context, u *User) error
	AddConsents(ctx context.Context, cs []UserConsent) error
	FindByEmail(ctx context.Context, email string) (*User, error)
	FindByID(ctx context.Context, id uuid.UUID) (*User, error)
	RecordLogin(ctx context.Context, id uuid.UUID, at time.Time, newHash *string) error
	MarkEmailVerified(ctx context.Context, id uuid.UUID, at time.Time) error
	SetPassword(ctx context.Context, id uuid.UUID, hash string, at time.Time) error
	CreateToken(ctx context.Context, t *AuthToken) error
	FindToken(ctx context.Context, hash string, purpose TokenPurpose) (*AuthToken, error)
	UseToken(ctx context.Context, id uuid.UUID, at time.Time) (bool, error)
	VoidTokens(ctx context.Context, userID uuid.UUID, purpose TokenPurpose, at time.Time) error
	LockUser(ctx context.Context, id uuid.UUID) (*User, error)
	FindOAuthAccount(ctx context.Context, p oauth.Provider, providerUserID string) (*OAuthAccount, error)
	OAuthAccounts(ctx context.Context, userID uuid.UUID) ([]OAuthAccount, error)
	CreateOAuthAccount(ctx context.Context, a *OAuthAccount) error
	DeleteOAuthAccounts(ctx context.Context, userID uuid.UUID, providers ...oauth.Provider) error
}

// Tx runs fn in one transaction (db.TxManager).
type Tx interface {
	Do(ctx context.Context, fn func(ctx context.Context) error) error
}

// Outbox queues jobs with the data (outbox.Writer).
type Outbox interface {
	Job(ctx context.Context, p mq.Payload) error
}

// Sessions starts, lists and ends sessions (session.Store).
type Sessions interface {
	Create(ctx context.Context, userID uuid.UUID, remember bool) (string, session.Session, error)
	Delete(ctx context.Context, token string) error
	DeleteUser(ctx context.Context, userID uuid.UUID, keepToken string) (int, error)
	List(ctx context.Context, userID uuid.UUID) ([]session.Session, error)
}

// Hasher hashes and checks passwords (password.Hasher).
type Hasher interface {
	Hash(plain string) (string, error)
	Verify(plain, encoded string) (ok, needsRehash bool, err error)
	DummyVerify(plain string)
}

// Client is who is calling, for rate limits.
type Client struct {
	IP string
}

// SignIn is a new session: the user, the cookie token and the session (its CSRF token).
type SignIn struct {
	User    *User
	Token   string
	Session session.Session
}

// Service is the identity business logic.
type Service struct {
	repo     Repo
	tx       Tx
	outbox   Outbox
	sessions Sessions
	hasher   Hasher
	limits   ratelimit.Checker
	oauth    oauth.Adapters
	clk      clock.Clock
	cfg      Config
}

// NewService wires the service.
func NewService(repo Repo, tx Tx, ob Outbox, sessions Sessions, hasher Hasher, limits ratelimit.Checker,
	providers oauth.Adapters, clk clock.Clock, cfg Config) *Service {
	cfg.IPLimit.Name, cfg.LoginEmailLimit.Name, cfg.EmailSendLimit.Name = ruleIP, ruleLoginEmail, ruleEmailSend
	return &Service{repo: repo, tx: tx, outbox: ob, sessions: sessions, hasher: hasher, limits: limits,
		oauth: providers, clk: clk, cfg: cfg}
}

var errBadLogin = apperr.New(http.StatusUnauthorized, "unauthenticated", "อีเมลหรือรหัสผ่านไม่ถูกต้อง")

// Register creates an email account, records the consents, queues the verification email and
// signs the new user in (remembered, like the FE).
func (s *Service) Register(ctx context.Context, c Client, in RegisterRequest) (*SignIn, error) {
	if err := s.allow(ctx, s.cfg.IPLimit, c.IP); err != nil {
		return nil, err
	}
	email := normaliseEmail(in.Email)
	first, last := strings.TrimSpace(in.FirstName), strings.TrimSpace(in.LastName)
	fields := map[string]string{}
	if first == "" {
		fields["firstName"] = "กรอกชื่อ"
	}
	if last == "" {
		fields["lastName"] = "กรอกนามสกุล"
	}
	if msg := passwordProblem(in.Password, email); msg != "" {
		fields["password"] = msg
	}
	if !in.AcceptTerms {
		fields["acceptTerms"] = "ต้องยอมรับข้อกำหนดและนโยบายก่อนสมัคร"
	}
	if len(fields) > 0 {
		return nil, apperr.Validation(fields)
	}
	hash, err := s.hasher.Hash(in.Password)
	if err != nil {
		return nil, err
	}

	now := s.clk.Now().UTC()
	u := &User{
		ID: ids.New(), Email: email, PasswordHash: &hash, FirstName: first, LastName: last,
		Language: "th", MarketingOptIn: in.Marketing, Status: StatusActive, JoinedVia: JoinedEmail,
		CreatedAt: now, UpdatedAt: now,
	}
	err = s.tx.Do(ctx, func(ctx context.Context) error {
		if err := s.repo.CreateUser(ctx, u); err != nil {
			return err
		}
		if err := s.repo.AddConsents(ctx, s.signUpConsents(u.ID, in.Marketing, now)); err != nil {
			return err
		}
		return s.outbox.Job(ctx, SendVerificationEmail{UserID: u.ID})
	})
	if errors.Is(err, ErrEmailTaken) {
		return nil, apperr.Conflict("", "อีเมลนี้มีบัญชีแล้ว ลองเข้าสู่ระบบหรือรีเซ็ตรหัสผ่าน")
	}
	if err != nil {
		return nil, err
	}
	logger.From(ctx).InfoContext(ctx, "user registered", "user_id", u.ID.String(), "email", mail.Mask(email))
	return s.startSession(ctx, u, "", true)
}

// signUpConsents are the consent records of a new account.
func (s *Service) signUpConsents(userID uuid.UUID, marketing bool, now time.Time) []UserConsent {
	consent := func(k ConsentKind, v string, granted bool) UserConsent {
		return UserConsent{ID: ids.New(), UserID: userID, Kind: k, Version: v, Granted: granted, CreatedAt: now}
	}
	return []UserConsent{
		consent(ConsentTerms, s.cfg.TermsVersion, true),
		consent(ConsentPrivacy, s.cfg.PrivacyVersion, true),
		consent(ConsentMarketing, s.cfg.PrivacyVersion, marketing),
	}
}

// Login checks email and password and replaces the caller's session (currentToken) with a new one.
// Unknown email, wrong password and password-less (OAuth) accounts all get the same 401; failed
// attempts are limited per email, all attempts per IP.
func (s *Service) Login(ctx context.Context, c Client, currentToken string, in LoginRequest) (*SignIn, error) {
	email := normaliseEmail(in.Email)
	if err := s.allow(ctx, s.cfg.IPLimit, c.IP); err != nil {
		return nil, err
	}
	res, err := s.limits.Exceeded(ctx, s.cfg.LoginEmailLimit, email)
	if err != nil {
		return nil, err
	}
	if !res.Allowed {
		return nil, apperr.RateLimited()
	}

	u, err := s.repo.FindByEmail(ctx, email)
	if err != nil {
		return nil, err
	}
	if u == nil || u.PasswordHash == nil {
		s.hasher.DummyVerify(in.Password)
		return nil, s.loginFailed(ctx, email)
	}
	ok, rehash, err := s.hasher.Verify(in.Password, *u.PasswordHash)
	if err != nil {
		return nil, fmt.Errorf("verify password of %s: %w", u.ID, err)
	}
	if !ok {
		return nil, s.loginFailed(ctx, email)
	}
	if !u.Active() {
		return nil, errBlocked()
	}

	var newHash *string
	if rehash {
		if h, err := s.hasher.Hash(in.Password); err == nil {
			newHash = &h
		}
	}
	now := s.clk.Now().UTC()
	if err := s.repo.RecordLogin(ctx, u.ID, now, newHash); err != nil {
		return nil, err
	}
	u.LastLoginAt = &now
	return s.startSession(ctx, u, currentToken, in.Remember)
}

// loginFailed counts a failed attempt for the email and returns the generic 401.
func (s *Service) loginFailed(ctx context.Context, email string) error {
	if _, err := s.limits.Allow(ctx, s.cfg.LoginEmailLimit, email); err != nil {
		return err
	}
	return errBadLogin
}

// startSession ends the caller's old session, if any (session fixation), and starts a new one.
func (s *Service) startSession(ctx context.Context, u *User, oldToken string, remember bool) (*SignIn, error) {
	if oldToken != "" {
		if err := s.sessions.Delete(ctx, oldToken); err != nil {
			return nil, err
		}
	}
	tok, sess, err := s.sessions.Create(ctx, u.ID, remember)
	if err != nil {
		return nil, err
	}
	return &SignIn{User: u, Token: tok, Session: sess}, nil
}

// Logout ends the session for token.
func (s *Service) Logout(ctx context.Context, token string) error {
	return s.sessions.Delete(ctx, token)
}

// Me returns the signed-in user, or nil.
func (s *Service) Me(ctx context.Context, userID uuid.UUID) (*User, error) {
	u, err := s.repo.FindByID(ctx, userID)
	if err != nil || u == nil || !u.Active() {
		return nil, err
	}
	return u, nil
}

// VerifyEmail marks the token's account verified and returns it. It never signs anyone in. A used
// link of an already verified account answers again (the user clicked twice).
func (s *Service) VerifyEmail(ctx context.Context, c Client, token string) (*User, error) {
	if err := s.allow(ctx, s.cfg.IPLimit, c.IP); err != nil {
		return nil, err
	}
	var out *User
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		t, err := s.repo.FindToken(ctx, HashToken(token), PurposeVerifyEmail)
		if err != nil {
			return err
		}
		if t == nil {
			return badLink()
		}
		u, err := s.repo.FindByID(ctx, t.UserID)
		if err != nil {
			return err
		}
		if u == nil || u.DeletedAt != nil {
			return badLink()
		}
		if t.UsedAt != nil {
			if u.EmailVerifiedAt != nil {
				out = u
				return nil
			}
			return badLink()
		}
		now := s.clk.Now().UTC()
		if !now.Before(t.ExpiresAt) {
			return apperr.Gone("ลิงก์ยืนยันหมดอายุแล้ว กรุณาขอลิงก์ใหม่")
		}
		used, err := s.repo.UseToken(ctx, t.ID, now)
		if err != nil {
			return err
		}
		if !used {
			return badLink()
		}
		if err := s.repo.MarkEmailVerified(ctx, u.ID, now); err != nil {
			return err
		}
		if u.EmailVerifiedAt == nil {
			u.EmailVerifiedAt = &now
		}
		out = u
		return nil
	})
	return out, err
}

// ResendVerification queues a new verification email unless the email is verified already.
func (s *Service) ResendVerification(ctx context.Context, userID uuid.UUID) error {
	if err := s.allow(ctx, s.cfg.EmailSendLimit, "user:"+userID.String()); err != nil {
		return err
	}
	u, err := s.repo.FindByID(ctx, userID)
	if err != nil {
		return err
	}
	if u == nil || !u.Active() || u.EmailVerifiedAt != nil {
		return nil
	}
	return s.tx.Do(ctx, func(ctx context.Context) error {
		return s.outbox.Job(ctx, SendVerificationEmail{UserID: u.ID})
	})
}

// ForgotPassword queues a reset email for an active account. It answers the same way whether or not
// the account exists, and a per-account limit is silent for the same reason.
func (s *Service) ForgotPassword(ctx context.Context, c Client, email string) error {
	if err := s.allow(ctx, s.cfg.IPLimit, c.IP); err != nil {
		return err
	}
	email = normaliseEmail(email)
	u, err := s.repo.FindByEmail(ctx, email)
	if err != nil {
		return err
	}
	if u == nil || !u.Active() {
		return nil
	}
	res, err := s.limits.Allow(ctx, s.cfg.EmailSendLimit, "user:"+u.ID.String())
	if err != nil {
		return err
	}
	if !res.Allowed {
		return nil
	}
	return s.tx.Do(ctx, func(ctx context.Context) error {
		return s.outbox.Job(ctx, SendPasswordReset{UserID: u.ID})
	})
}

// ResetPassword sets a new password with a reset token, voids the other reset links and signs the
// account out everywhere.
func (s *Service) ResetPassword(ctx context.Context, c Client, in ResetPasswordRequest) error {
	if err := s.allow(ctx, s.cfg.IPLimit, c.IP); err != nil {
		return err
	}
	var userID uuid.UUID
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		t, err := s.repo.FindToken(ctx, HashToken(in.Token), PurposeResetPassword)
		if err != nil {
			return err
		}
		if t == nil || t.UsedAt != nil {
			return badLink()
		}
		now := s.clk.Now().UTC()
		if !now.Before(t.ExpiresAt) {
			return apperr.Gone("ลิงก์รีเซ็ตรหัสผ่านหมดอายุแล้ว กรุณาขอลิงก์ใหม่")
		}
		u, err := s.repo.FindByID(ctx, t.UserID)
		if err != nil {
			return err
		}
		if u == nil || !u.Active() {
			return badLink()
		}
		if msg := passwordProblem(in.Password, u.Email); msg != "" {
			return apperr.Validation(map[string]string{"password": msg})
		}
		hash, err := s.hasher.Hash(in.Password)
		if err != nil {
			return err
		}
		used, err := s.repo.UseToken(ctx, t.ID, now)
		if err != nil {
			return err
		}
		if !used {
			return badLink()
		}
		if err := s.repo.SetPassword(ctx, u.ID, hash, now); err != nil {
			return err
		}
		// Whoever registered this email without verifying it may have linked their own Google/LINE; the
		// reset link proves who owns the email, so those links go.
		if u.EmailVerifiedAt == nil {
			if err := s.repo.DeleteOAuthAccounts(ctx, u.ID); err != nil {
				return err
			}
		}
		userID = u.ID
		return s.repo.VoidTokens(ctx, u.ID, PurposeResetPassword, now)
	})
	if err != nil {
		return err
	}
	_, err = s.sessions.DeleteUser(ctx, userID, "")
	return err
}

// LoadPrincipal is the auth.PrincipalLoader: nil for unknown, deleted, suspended or banned users.
func (s *Service) LoadPrincipal(ctx context.Context, userID uuid.UUID) (*auth.Principal, error) {
	u, err := s.Me(ctx, userID)
	if err != nil || u == nil {
		return nil, err
	}
	p := &auth.Principal{UserID: u.ID, EmailVerified: u.EmailVerifiedAt != nil}
	if u.AccountType != nil {
		p.AccountType = string(*u.AccountType)
	}
	return p, nil
}

func (s *Service) allow(ctx context.Context, rule ratelimit.Rule, key string) error {
	res, err := s.limits.Allow(ctx, rule, key)
	if err != nil {
		return err
	}
	if !res.Allowed {
		return apperr.RateLimited()
	}
	return nil
}

func errBlocked() error {
	return apperr.Forbidden("", "บัญชีนี้ถูกระงับการใช้งาน กรุณาติดต่อฝ่ายช่วยเหลือ")
}

func badLink() error {
	return apperr.BadRequest("ลิงก์ไม่ถูกต้องหรือถูกใช้ไปแล้ว")
}

// HashToken is how emailed tokens are stored: hex SHA-256.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func normaliseEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

var hasDigit = regexp.MustCompile(`\d`)

// passwordProblem returns the Thai error for a password that breaks the FE's required rules
// (proptech-web auth-schemas.ts), or "".
func passwordProblem(pw, email string) string {
	switch n := utf8.RuneCountInString(pw); {
	case n < 8:
		return "รหัสผ่านต้องมีอย่างน้อย 8 ตัวอักษร"
	case len(pw) > 128:
		return "รหัสผ่านต้องไม่เกิน 128 ตัวอักษร"
	case !hasDigit.MatchString(pw):
		return "รหัสผ่านต้องมีตัวเลขอย่างน้อย 1 ตัว"
	}
	if local, _, _ := strings.Cut(strings.ToLower(email), "@"); local != "" && strings.Contains(strings.ToLower(pw), local) {
		return "รหัสผ่านต้องไม่มีชื่ออีเมลของคุณ"
	}
	return ""
}
