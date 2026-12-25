package identity

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
)

const maxNameLen = 80

// providerNames are the names shown to users.
var providerNames = map[oauth.Provider]string{oauth.Google: "Google", oauth.LINE: "LINE"}

// OAuthLogin signs in with a provider account and replaces the caller's session. A first sign-in
// links the account with the same email (only when both sides verified it) or creates a new one.
func (s *Service) OAuthLogin(ctx context.Context, c Client, currentToken string, p oauth.Provider, code string) (*SignIn, error) {
	if err := s.allow(ctx, s.cfg.IPLimit, c.IP); err != nil {
		return nil, err
	}
	prof, err := s.oauthProfile(ctx, p, oauth.Request{Code: code})
	if err != nil {
		return nil, err
	}
	var u *User
	// A concurrent first sign-in (double click) can win the insert; the second try then finds its rows.
	for range 2 {
		err = s.tx.Do(ctx, func(ctx context.Context) (err error) {
			u, err = s.resolveOAuthUser(ctx, p, prof)
			return err
		})
		if !errors.Is(err, ErrEmailTaken) && !errors.Is(err, ErrOAuthTaken) {
			break
		}
	}
	if errors.Is(err, ErrEmailTaken) || errors.Is(err, ErrOAuthTaken) {
		return nil, apperr.Conflict("", "เชื่อมต่อบัญชีไม่สำเร็จ กรุณาลองอีกครั้ง")
	}
	if err != nil {
		return nil, err
	}
	return s.startSession(ctx, c, u, currentToken, true)
}

// resolveOAuthUser finds, links or creates the user behind a provider account. Runs in a transaction.
func (s *Service) resolveOAuthUser(ctx context.Context, p oauth.Provider, prof oauth.Profile) (*User, error) {
	now := s.clk.Now().UTC()
	acc, err := s.repo.FindOAuthAccount(ctx, p, prof.UserID)
	if err != nil {
		return nil, err
	}
	if acc != nil {
		u, err := s.repo.FindByID(ctx, acc.UserID)
		if err != nil {
			return nil, err
		}
		if u == nil || !u.Active() {
			return nil, errBlocked()
		}
		u.LastLoginAt = &now
		return u, s.repo.RecordLogin(ctx, u.ID, now, nil)
	}

	name := providerNames[p]
	email := normaliseEmail(prof.Email)
	if email == "" {
		return nil, apperr.Conflict("email_required",
			"บัญชี "+name+" นี้ไม่ได้แชร์อีเมล กรุณาสมัครด้วยอีเมลแล้วเชื่อม "+name+" ในหน้าโปรไฟล์")
	}
	u, err := s.repo.FindByEmail(ctx, email)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return s.createOAuthUser(ctx, p, prof, email)
	}
	// Linking on an unverified email would hand the account to whoever typed that email first.
	if !prof.EmailVerified || u.EmailVerifiedAt == nil {
		return nil, apperr.Conflict("account_exists",
			"อีเมลนี้มีบัญชีแล้ว กรุณาเข้าสู่ระบบด้วยรหัสผ่าน แล้วเชื่อม "+name+" ในหน้าโปรไฟล์")
	}
	if !u.Active() {
		return nil, errBlocked()
	}
	if err := s.linkOAuth(ctx, u.ID, p, prof); err != nil {
		return nil, err
	}
	u.LastLoginAt = &now
	return u, s.repo.RecordLogin(ctx, u.ID, now, nil)
}

// createOAuthUser creates a password-less account. The sign-in page says that signing in accepts the
// terms, so those consents are recorded; marketing stays off until the user turns it on.
func (s *Service) createOAuthUser(ctx context.Context, p oauth.Provider, prof oauth.Profile, email string) (*User, error) {
	now := s.clk.Now().UTC()
	u := &User{
		ID: ids.New(), Email: email, FirstName: nameOr(prof.FirstName, "ผู้ใช้"), LastName: nameOr(prof.LastName, providerNames[p]),
		Language: "th", Status: StatusActive, JoinedVia: JoinedVia(p), LastLoginAt: &now, CreatedAt: now, UpdatedAt: now,
	}
	if prof.EmailVerified {
		u.EmailVerifiedAt = &now
	}
	if err := s.repo.CreateUser(ctx, u); err != nil {
		return nil, err
	}
	if err := s.repo.AddConsents(ctx, s.signUpConsents(u.ID, false, now)); err != nil {
		return nil, err
	}
	if err := s.linkOAuth(ctx, u.ID, p, prof); err != nil {
		return nil, err
	}
	if !prof.EmailVerified {
		if err := s.outbox.Job(ctx, SendVerificationEmail{UserID: u.ID}); err != nil {
			return nil, err
		}
	}
	logger.From(ctx).InfoContext(ctx, "user registered", "user_id", u.ID.String(), "via", string(p))
	return u, nil
}

// LinkAccount links a provider account to the signed-in user and returns the profile.
func (s *Service) LinkAccount(ctx context.Context, userID uuid.UUID, sessionID string, p oauth.Provider, code string) (*ProfileDTO, error) {
	u, err := s.Me(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, apperr.Unauthenticated()
	}
	prof, err := s.oauthProfile(ctx, p, oauth.Request{Code: code, EmailHint: u.Email})
	if err != nil {
		return nil, err
	}
	err = s.tx.Do(ctx, func(ctx context.Context) error {
		acc, err := s.repo.FindOAuthAccount(ctx, p, prof.UserID)
		if err != nil {
			return err
		}
		if acc != nil && acc.UserID == userID {
			return nil
		}
		if acc != nil {
			return errLinkedElsewhere(p)
		}
		return s.linkOAuth(ctx, userID, p, prof)
	})
	if errors.Is(err, ErrOAuthTaken) {
		return nil, errLinkedElsewhere(p)
	}
	if err != nil {
		return nil, err
	}
	return s.Profile(ctx, userID, sessionID)
}

// UnlinkAccount removes a provider from the signed-in user and returns the profile. It refuses to
// remove the only way left to sign in. Unlinking a provider that isn't linked is fine.
func (s *Service) UnlinkAccount(ctx context.Context, userID uuid.UUID, sessionID string, p oauth.Provider) (*ProfileDTO, error) {
	if !p.Valid() {
		return nil, apperr.NotFound("provider")
	}
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		// The lock keeps two unlinks at once from each counting the other's provider as still there.
		u, err := s.repo.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		if u == nil {
			return apperr.Unauthenticated()
		}
		accs, err := s.repo.OAuthAccounts(ctx, userID)
		if err != nil {
			return err
		}
		if len(accs) == 1 && accs[0].Provider == p && u.PasswordHash == nil {
			return apperr.Conflict("last_sign_in_method",
				"นี่เป็นวิธีเข้าสู่ระบบเดียวของคุณ กรุณาตั้งรหัสผ่านหรือเชื่อมบัญชีอื่นก่อน")
		}
		return s.repo.DeleteOAuthAccounts(ctx, userID, p)
	})
	if err != nil {
		return nil, err
	}
	return s.Profile(ctx, userID, sessionID)
}

// linkOAuth links prof; 409 when the user already has another account of this provider.
func (s *Service) linkOAuth(ctx context.Context, userID uuid.UUID, p oauth.Provider, prof oauth.Profile) error {
	accs, err := s.repo.OAuthAccounts(ctx, userID)
	if err != nil {
		return err
	}
	for _, a := range accs {
		if a.Provider == p && a.ProviderUserID == prof.UserID {
			return nil // a concurrent request linked it after we looked
		}
		if a.Provider == p {
			return apperr.Conflict("", "บัญชีของคุณเชื่อมกับ "+providerNames[p]+" บัญชีอื่นอยู่แล้ว")
		}
	}
	now := s.clk.Now().UTC()
	a := &OAuthAccount{ID: ids.New(), UserID: userID, Provider: p, ProviderUserID: prof.UserID, CreatedAt: now, UpdatedAt: now}
	if e := normaliseEmail(prof.Email); e != "" {
		a.Email = &e
	}
	return s.repo.CreateOAuthAccount(ctx, a)
}

// oauthProfile asks the provider who the code belongs to.
func (s *Service) oauthProfile(ctx context.Context, p oauth.Provider, r oauth.Request) (oauth.Profile, error) {
	ad, ok := s.oauth[p]
	if !ok {
		return oauth.Profile{}, apperr.NotFound("provider")
	}
	prof, err := ad.Profile(ctx, r)
	if errors.Is(err, oauth.ErrInvalidCode) {
		return oauth.Profile{}, apperr.BadRequest("การเชื่อมต่อหมดอายุหรือไม่ถูกต้อง กรุณาลองอีกครั้ง")
	}
	if err == nil && prof.UserID == "" {
		err = errors.New("profile without a user id")
	}
	if err != nil {
		return oauth.Profile{}, apperr.Upstream(string(p), err)
	}
	return prof, nil
}

func errLinkedElsewhere(p oauth.Provider) error {
	return apperr.Conflict("", "บัญชี "+providerNames[p]+" นี้เชื่อมกับผู้ใช้อื่นแล้ว")
}

// nameOr trims and caps a provider's name, or returns def when it is blank.
func nameOr(name, def string) string {
	r := []rune(strings.TrimSpace(name))
	if len(r) == 0 {
		return def
	}
	return string(r[:min(len(r), maxNameLen)])
}
