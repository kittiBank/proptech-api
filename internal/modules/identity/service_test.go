package identity

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/modules/notification"
	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
	"github.com/kittiBank/proptech-api/internal/platform/password"
	"github.com/kittiBank/proptech-api/internal/platform/ratelimit"
	"github.com/kittiBank/proptech-api/internal/platform/session"
)

var now = time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)

// --- fakes -------------------------------------------------------------------

type fakeRepo struct {
	users    map[uuid.UUID]*User
	tokens   map[string]*AuthToken
	consents []UserConsent
	oauth    []OAuthAccount
	exports  map[uuid.UUID]*DataExport
	agents   []AgentProfile
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{users: map[uuid.UUID]*User{}, tokens: map[string]*AuthToken{}}
}

func (f *fakeRepo) CreateUser(_ context.Context, u *User) error {
	for _, x := range f.users {
		if strings.EqualFold(x.Email, u.Email) && x.DeletedAt == nil {
			return ErrEmailTaken
		}
	}
	cp := *u
	f.users[u.ID] = &cp
	return nil
}

func (f *fakeRepo) AddConsents(_ context.Context, cs []UserConsent) error {
	f.consents = append(f.consents, cs...)
	return nil
}

func (f *fakeRepo) FindByEmail(_ context.Context, email string) (*User, error) {
	for _, u := range f.users {
		if strings.EqualFold(u.Email, email) && u.DeletedAt == nil {
			cp := *u
			return &cp, nil
		}
	}
	return nil, nil
}

func (f *fakeRepo) FindByID(_ context.Context, id uuid.UUID) (*User, error) {
	if u := f.users[id]; u != nil {
		cp := *u
		return &cp, nil
	}
	return nil, nil
}

func (f *fakeRepo) RecordLogin(_ context.Context, id uuid.UUID, at time.Time, newHash *string) error {
	f.users[id].LastLoginAt = &at
	if newHash != nil {
		f.users[id].PasswordHash = newHash
	}
	return nil
}

func (f *fakeRepo) MarkEmailVerified(_ context.Context, id uuid.UUID, at time.Time) error {
	if f.users[id].EmailVerifiedAt == nil {
		f.users[id].EmailVerifiedAt = &at
	}
	return nil
}

func (f *fakeRepo) SetPassword(_ context.Context, id uuid.UUID, hash string, at time.Time) error {
	f.users[id].PasswordHash, f.users[id].PasswordChangedAt = &hash, &at
	return nil
}

func (f *fakeRepo) CreateToken(_ context.Context, t *AuthToken) error {
	cp := *t
	f.tokens[t.TokenHash] = &cp
	return nil
}

func (f *fakeRepo) FindToken(_ context.Context, hash string, p TokenPurpose) (*AuthToken, error) {
	if t := f.tokens[hash]; t != nil && t.Purpose == p {
		cp := *t
		return &cp, nil
	}
	return nil, nil
}

func (f *fakeRepo) UseToken(_ context.Context, id uuid.UUID, at time.Time) (bool, error) {
	for _, t := range f.tokens {
		if t.ID == id {
			if t.UsedAt != nil {
				return false, nil
			}
			t.UsedAt = &at
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeRepo) VoidTokens(_ context.Context, userID uuid.UUID, p TokenPurpose, at time.Time) error {
	for _, t := range f.tokens {
		if t.UserID == userID && t.Purpose == p && t.UsedAt == nil {
			t.UsedAt = &at
		}
	}
	return nil
}

type fakeSessions struct {
	created []uuid.UUID
	deleted []string
	ended   map[uuid.UUID]string // user → kept token
}

func (f *fakeSessions) Create(_ context.Context, uid uuid.UUID, remember bool, device string) (string, session.Session, error) {
	f.created = append(f.created, uid)
	return "tok-" + uid.String(), session.Session{UserID: uid, CSRF: "csrf", Remember: remember, Device: device}, nil
}

func (f *fakeSessions) Delete(_ context.Context, tok string) error {
	f.deleted = append(f.deleted, tok)
	return nil
}

func (f *fakeSessions) DeleteUser(_ context.Context, uid uuid.UUID, keep string) (int, error) {
	if f.ended == nil {
		f.ended = map[uuid.UUID]string{}
	}
	f.ended[uid] = keep
	return 1, nil
}

type fakeOutbox struct {
	jobs    []mq.Payload
	delayed []delayedJob
}

func (f *fakeOutbox) Job(_ context.Context, p mq.Payload) error {
	f.jobs = append(f.jobs, p)
	return nil
}

type noTx struct{}

func (noTx) Do(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

// limiter blocks the rules named in block.
type limiter struct{ block map[string]bool }

func (l limiter) Allow(_ context.Context, r ratelimit.Rule, _ string) (ratelimit.Result, error) {
	if l.block[r.Name] {
		return ratelimit.Result{RetryAfter: time.Minute}, nil
	}
	return ratelimit.Result{Allowed: true}, nil
}

func (l limiter) Exceeded(ctx context.Context, r ratelimit.Rule, k string) (ratelimit.Result, error) {
	return l.Allow(ctx, r, k)
}

type fixture struct {
	svc      *Service
	repo     *fakeRepo
	sessions *fakeSessions
	outbox   *fakeOutbox
	hasher   *password.Hasher
	clk      *clock.Fake
	google   *fakeOAuth
	line     *fakeOAuth
	files    *fakeFiles
	prefs    *fakePrefs
	sms      *fakeSMS
}

func newFixture(t *testing.T, block ...string) *fixture {
	t.Helper()
	f := &fixture{
		repo: newFakeRepo(), sessions: &fakeSessions{}, outbox: &fakeOutbox{},
		hasher: password.NewHasher(password.Params{MemoryKiB: 1024, Iterations: 1, Parallelism: 1}),
		clk:    clock.NewFake(now), google: &fakeOAuth{}, line: &fakeOAuth{},
		files: &fakeFiles{objects: map[string][]byte{}}, prefs: &fakePrefs{saved: map[uuid.UUID]notification.Matrix{}}, sms: &fakeSMS{},
	}
	l := limiter{block: map[string]bool{}}
	for _, b := range block {
		l.block[b] = true
	}
	f.svc = NewService(Deps{
		Repo: f.repo, Tx: noTx{}, Outbox: f.outbox, Sessions: f.sessions, Hasher: f.hasher, Limits: l,
		OAuth: oauth.Adapters{oauth.Google: f.google, oauth.LINE: f.line}, SMS: f.sms, OTP: &fakeOTP{},
		Files: f.files, Preferences: f.prefs, Clock: f.clk,
	}, testServiceConfig())
	return f
}

func testServiceConfig() Config {
	r := ratelimit.Rule{Limit: 10, Window: time.Minute}
	return Config{
		TermsVersion: "2026-11", PrivacyVersion: "2026-11",
		IPLimit: r, LoginEmailLimit: r, EmailSendLimit: r, OTPSendLimit: r, ExportLimit: r,
		AvatarBucket: "photos", ExportBucket: "exports", AvatarMaxBytes: 1 << 20, ExportLinkTTL: 72 * time.Hour, DeleteGrace: 30 * 24 * time.Hour,
		VerifyTokenTTL: 48 * time.Hour, ResetTokenTTL: time.Hour, WebURL: "http://localhost:3000",
	}
}

func (f *fixture) addUser(t *testing.T, email, pw string, mutate ...func(*User)) *User {
	t.Helper()
	h, err := f.hasher.Hash(pw)
	require.NoError(t, err)
	u := &User{
		ID: ids.New(), Email: email, PasswordHash: &h, FirstName: "สมหญิง", LastName: "ใจดี",
		Language: "th", Status: StatusActive, JoinedVia: JoinedEmail, CreatedAt: now,
	}
	for _, m := range mutate {
		m(u)
	}
	require.NoError(t, f.repo.CreateUser(t.Context(), u))
	return u
}

func (f *fixture) addToken(t *testing.T, u *User, p TokenPurpose, raw string, expires time.Time) {
	t.Helper()
	require.NoError(t, f.repo.CreateToken(t.Context(), &AuthToken{
		ID: ids.New(), UserID: u.ID, Purpose: p, TokenHash: HashToken(raw), ExpiresAt: expires, CreatedAt: now,
	}))
}

func code(t *testing.T, err error) (int, string) {
	t.Helper()
	ae, ok := apperr.As(err)
	require.True(t, ok, "want *apperr.Error, got %v", err)
	return ae.Status, ae.Code
}

var client = Client{IP: "10.0.0.1", Device: "Mac, Chrome"}

func validRegister() RegisterRequest {
	return RegisterRequest{
		FirstName: " สมชาย ", LastName: "ใจดี", Email: "Somchai@Example.com", Password: "Password1",
		AcceptTerms: true, Marketing: true,
	}
}

// --- register ------------------------------------------------------------------

func TestService_Register(t *testing.T) {
	f := newFixture(t)
	res, err := f.svc.Register(t.Context(), client, validRegister())
	require.NoError(t, err)

	u := f.repo.users[res.User.ID]
	require.NotNil(t, u)
	assert.Equal(t, "somchai@example.com", u.Email, "stored lowercased")
	assert.Equal(t, "สมชาย", u.FirstName, "trimmed")
	assert.Nil(t, u.EmailVerifiedAt)
	assert.Equal(t, JoinedEmail, u.JoinedVia)
	assert.True(t, u.MarketingOptIn)
	ok, _, err := f.hasher.Verify("Password1", *u.PasswordHash)
	require.NoError(t, err)
	assert.True(t, ok)

	require.Len(t, f.repo.consents, 3)
	kinds := map[ConsentKind]bool{}
	for _, c := range f.repo.consents {
		kinds[c.Kind] = c.Granted
		assert.Equal(t, "2026-11", c.Version)
	}
	assert.Equal(t, map[ConsentKind]bool{ConsentTerms: true, ConsentPrivacy: true, ConsentMarketing: true}, kinds)

	assert.Equal(t, []mq.Payload{SendVerificationEmail{UserID: u.ID}}, f.outbox.jobs)
	assert.Equal(t, []uuid.UUID{u.ID}, f.sessions.created, "signed in after sign-up")
	assert.True(t, res.Session.Remember)
	assert.Equal(t, "Mac, Chrome", res.Session.Device)
	assert.NotEmpty(t, res.Token)
}

func TestService_Register_emailTaken(t *testing.T) {
	f := newFixture(t)
	f.addUser(t, "somchai@example.com", "Password1")
	_, err := f.svc.Register(t.Context(), client, validRegister())
	status, c := code(t, err)
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, "conflict", c)
	assert.Empty(t, f.outbox.jobs)
	assert.Empty(t, f.sessions.created)
}

func TestService_Register_rules(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(*RegisterRequest)
		field  string
	}{
		"short password":        {func(r *RegisterRequest) { r.Password = "Pass1" }, "password"},
		"no digit":              {func(r *RegisterRequest) { r.Password = "Password" }, "password"},
		"password has email":    {func(r *RegisterRequest) { r.Password = "somchai123" }, "password"},
		"terms not accepted":    {func(r *RegisterRequest) { r.AcceptTerms = false }, "acceptTerms"},
		"blank name after trim": {func(r *RegisterRequest) { r.FirstName = "   " }, "firstName"},
		"blank last after trim": {func(r *RegisterRequest) { r.LastName = "  " }, "lastName"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			in := validRegister()
			tc.mutate(&in)
			_, err := f.svc.Register(t.Context(), client, in)
			ae, ok := apperr.As(err)
			require.True(t, ok)
			assert.Equal(t, "validation_failed", ae.Code)
			assert.Contains(t, ae.Fields, tc.field)
			assert.Empty(t, f.repo.users)
		})
	}
}

func TestService_Register_rateLimited(t *testing.T) {
	f := newFixture(t, "auth_ip")
	_, err := f.svc.Register(t.Context(), client, validRegister())
	status, _ := code(t, err)
	assert.Equal(t, http.StatusTooManyRequests, status)
}

// --- login -----------------------------------------------------------------------

func TestService_Login(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "somying@example.com", "Password1")

	res, err := f.svc.Login(t.Context(), client, "old-token", LoginRequest{Email: " SOMYING@example.com ", Password: "Password1"})
	require.NoError(t, err)
	assert.Equal(t, u.ID, res.User.ID)
	assert.False(t, res.Session.Remember)
	assert.Equal(t, []string{"old-token"}, f.sessions.deleted, "the old session is replaced (fixation)")
	assert.Equal(t, now, *f.repo.users[u.ID].LastLoginAt)
}

func TestService_Login_wrongPasswordOrUnknownEmail(t *testing.T) {
	f := newFixture(t)
	f.addUser(t, "somying@example.com", "Password1")
	for _, in := range []LoginRequest{
		{Email: "somying@example.com", Password: "wrong1234"},
		{Email: "nobody@example.com", Password: "Password1"},
	} {
		_, err := f.svc.Login(t.Context(), client, "", in)
		ae, ok := apperr.As(err)
		require.True(t, ok)
		assert.Equal(t, http.StatusUnauthorized, ae.Status)
		assert.Equal(t, "อีเมลหรือรหัสผ่านไม่ถูกต้อง", ae.Message, "same answer for both")
	}
	assert.Empty(t, f.sessions.created)
}

func TestService_Login_oauthOnlyAccount(t *testing.T) {
	f := newFixture(t)
	f.addUser(t, "g@example.com", "x", func(u *User) { u.PasswordHash = nil; u.JoinedVia = JoinedGoogle })
	_, err := f.svc.Login(t.Context(), client, "", LoginRequest{Email: "g@example.com", Password: "x"})
	status, _ := code(t, err)
	assert.Equal(t, http.StatusUnauthorized, status)
}

func TestService_Login_suspended(t *testing.T) {
	f := newFixture(t)
	f.addUser(t, "s@example.com", "Password1", func(u *User) { u.Status = StatusSuspended })

	_, err := f.svc.Login(t.Context(), client, "", LoginRequest{Email: "s@example.com", Password: "wrong1234"})
	status, _ := code(t, err)
	assert.Equal(t, http.StatusUnauthorized, status, "status is only revealed after a correct password")

	_, err = f.svc.Login(t.Context(), client, "", LoginRequest{Email: "s@example.com", Password: "Password1"})
	status, c := code(t, err)
	assert.Equal(t, http.StatusForbidden, status)
	assert.Equal(t, "forbidden", c)
}

func TestService_Login_rehashesOldParams(t *testing.T) {
	f := newFixture(t)
	old := password.NewHasher(password.Params{MemoryKiB: 2048, Iterations: 1, Parallelism: 1})
	h, _ := old.Hash("Password1")
	u := f.addUser(t, "r@example.com", "x", func(u *User) { u.PasswordHash = &h })

	_, err := f.svc.Login(t.Context(), client, "", LoginRequest{Email: "r@example.com", Password: "Password1"})
	require.NoError(t, err)
	assert.NotEqual(t, h, *f.repo.users[u.ID].PasswordHash)
	assert.Contains(t, *f.repo.users[u.ID].PasswordHash, "m=1024")
}

func TestService_Login_limits(t *testing.T) {
	for _, rule := range []string{"auth_ip", "login_email"} {
		f := newFixture(t, rule)
		f.addUser(t, "somying@example.com", "Password1")
		_, err := f.svc.Login(t.Context(), client, "", LoginRequest{Email: "somying@example.com", Password: "Password1"})
		status, _ := code(t, err)
		assert.Equal(t, http.StatusTooManyRequests, status, rule)
	}
}

// --- verify email ----------------------------------------------------------------

func TestService_VerifyEmail(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "v@example.com", "Password1")
	f.addToken(t, u, PurposeVerifyEmail, "raw-token", now.Add(time.Hour))

	got, err := f.svc.VerifyEmail(t.Context(), client, "raw-token")
	require.NoError(t, err)
	assert.Equal(t, u.ID, got.ID)
	assert.NotNil(t, got.EmailVerifiedAt)
	assert.Empty(t, f.sessions.created, "verifying never signs in")

	again, err := f.svc.VerifyEmail(t.Context(), client, "raw-token")
	require.NoError(t, err, "a used link of a verified account still answers 200")
	assert.NotNil(t, again.EmailVerifiedAt)
}

func TestService_VerifyEmail_badTokens(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "v@example.com", "Password1")
	f.addToken(t, u, PurposeVerifyEmail, "expired", now.Add(-time.Second))
	f.addToken(t, u, PurposeResetPassword, "reset-token", now.Add(time.Hour))

	_, err := f.svc.VerifyEmail(t.Context(), client, "expired")
	status, _ := code(t, err)
	assert.Equal(t, http.StatusGone, status)

	for _, tok := range []string{"unknown", "reset-token"} {
		_, err = f.svc.VerifyEmail(t.Context(), client, tok)
		status, _ = code(t, err)
		assert.Equal(t, http.StatusBadRequest, status, tok)
	}
}

func TestService_VerifyEmail_voidedTokenOfUnverifiedUser(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "v@example.com", "Password1")
	f.addToken(t, u, PurposeVerifyEmail, "old", now.Add(time.Hour))
	require.NoError(t, f.repo.VoidTokens(t.Context(), u.ID, PurposeVerifyEmail, now))

	_, err := f.svc.VerifyEmail(t.Context(), client, "old")
	status, _ := code(t, err)
	assert.Equal(t, http.StatusBadRequest, status, "a replaced link no longer works")
}

// --- resend / forgot ---------------------------------------------------------------

func TestService_ResendVerification(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "v@example.com", "Password1")
	require.NoError(t, f.svc.ResendVerification(t.Context(), u.ID))
	assert.Equal(t, []mq.Payload{SendVerificationEmail{UserID: u.ID}}, f.outbox.jobs)

	verified := f.addUser(t, "done@example.com", "Password1", func(u *User) { u.EmailVerifiedAt = &now })
	require.NoError(t, f.svc.ResendVerification(t.Context(), verified.ID))
	assert.Len(t, f.outbox.jobs, 1, "already verified: nothing to send")
}

func TestService_ResendVerification_limited(t *testing.T) {
	f := newFixture(t, "email_send")
	u := f.addUser(t, "v@example.com", "Password1")
	status, _ := code(t, f.svc.ResendVerification(t.Context(), u.ID))
	assert.Equal(t, http.StatusTooManyRequests, status)
}

func TestService_ForgotPassword(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "f@example.com", "Password1")
	f.addUser(t, "gone@example.com", "Password1", func(u *User) { u.Status = StatusBanned })

	require.NoError(t, f.svc.ForgotPassword(t.Context(), client, "F@example.com"))
	require.NoError(t, f.svc.ForgotPassword(t.Context(), client, "nobody@example.com"), "unknown email: same answer")
	require.NoError(t, f.svc.ForgotPassword(t.Context(), client, "gone@example.com"), "banned: same answer, no email")
	assert.Equal(t, []mq.Payload{SendPasswordReset{UserID: u.ID}}, f.outbox.jobs)
}

func TestService_ForgotPassword_limitedSilently(t *testing.T) {
	f := newFixture(t, "email_send")
	f.addUser(t, "f@example.com", "Password1")
	require.NoError(t, f.svc.ForgotPassword(t.Context(), client, "f@example.com"),
		"per-email limit answers 202 too, so it doesn't reveal the account")
	assert.Empty(t, f.outbox.jobs)

	f = newFixture(t, "auth_ip")
	status, _ := code(t, f.svc.ForgotPassword(t.Context(), client, "f@example.com"))
	assert.Equal(t, http.StatusTooManyRequests, status, "per-IP limit is a real 429")
}

// --- reset password ----------------------------------------------------------------

func TestService_ResetPassword(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "r@example.com", "Password1")
	f.addToken(t, u, PurposeResetPassword, "reset", now.Add(time.Hour))
	f.addToken(t, u, PurposeResetPassword, "other", now.Add(time.Hour))

	require.NoError(t, f.svc.ResetPassword(t.Context(), client, ResetPasswordRequest{Token: "reset", Password: "NewPass99"}))
	ok, _, _ := f.hasher.Verify("NewPass99", *f.repo.users[u.ID].PasswordHash)
	assert.True(t, ok)
	assert.Equal(t, now, *f.repo.users[u.ID].PasswordChangedAt)
	assert.Equal(t, map[uuid.UUID]string{u.ID: ""}, f.sessions.ended, "every device signed out")
	assert.NotNil(t, f.repo.tokens[HashToken("other")].UsedAt, "other reset links voided")

	err := f.svc.ResetPassword(t.Context(), client, ResetPasswordRequest{Token: "reset", Password: "NewPass99"})
	status, _ := code(t, err)
	assert.Equal(t, http.StatusBadRequest, status, "single use")
}

func TestService_ResetPassword_errors(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "rosa@example.com", "Password1")
	f.addToken(t, u, PurposeResetPassword, "expired", now.Add(-time.Minute))
	f.addToken(t, u, PurposeResetPassword, "ok", now.Add(time.Hour))

	status, _ := code(t, f.svc.ResetPassword(t.Context(), client, ResetPasswordRequest{Token: "expired", Password: "NewPass99"}))
	assert.Equal(t, http.StatusGone, status)
	status, _ = code(t, f.svc.ResetPassword(t.Context(), client, ResetPasswordRequest{Token: "nope", Password: "NewPass99"}))
	assert.Equal(t, http.StatusBadRequest, status)

	err := f.svc.ResetPassword(t.Context(), client, ResetPasswordRequest{Token: "ok", Password: "rosa12345"})
	ae, _ := apperr.As(err)
	require.NotNil(t, ae)
	assert.Equal(t, "validation_failed", ae.Code, "password may not contain the email name")
	assert.Nil(t, f.repo.tokens[HashToken("ok")].UsedAt, "a rejected password doesn't burn the token")
}

// --- principal / me ----------------------------------------------------------------

func TestService_LoadPrincipal(t *testing.T) {
	f := newFixture(t)
	owner := AccountOwner
	u := f.addUser(t, "p@example.com", "Password1", func(u *User) { u.AccountType = &owner; u.EmailVerifiedAt = &now })
	p, err := f.svc.LoadPrincipal(t.Context(), u.ID)
	require.NoError(t, err)
	require.NotNil(t, p)
	assert.Equal(t, "owner", p.AccountType)
	assert.True(t, p.EmailVerified)

	banned := f.addUser(t, "b@example.com", "Password1", func(u *User) { u.Status = StatusBanned })
	deleted := f.addUser(t, "d@example.com", "Password1", func(u *User) { u.DeletedAt = &now })
	for _, id := range []uuid.UUID{banned.ID, deleted.ID, ids.New()} {
		p, err := f.svc.LoadPrincipal(t.Context(), id)
		require.NoError(t, err)
		assert.Nil(t, p)
	}
}

func TestToUserDTO(t *testing.T) {
	dev, agent := AccountDeveloper, AccountAgent
	u := &User{ID: ids.New(), FirstName: "a", LastName: "b", Email: "e@x.co", EmailVerifiedAt: &now, OnboardedAt: &now,
		AccountType: &agent, Preferences: JSONB(`{"intent":"buy"}`)}
	d := ToUserDTO(u)
	assert.True(t, d.EmailVerified)
	assert.True(t, d.Onboarded)
	assert.Equal(t, "agent", *d.Role)
	assert.JSONEq(t, `{"intent":"buy"}`, string(d.Preferences))

	u.AccountType = &dev
	assert.Nil(t, ToUserDTO(u).Role, "developer isn't a FE UserRole")
}

func TestPasswordRules(t *testing.T) {
	assert.Empty(t, passwordProblem("Password1", "somchai@example.com"))
	assert.NotEmpty(t, passwordProblem("Somchai99x", "somchai@example.com"), "case-insensitive email check")
	assert.NotEmpty(t, passwordProblem(strings.Repeat("a1", 65), "x@y.co"), "max 128")
}
