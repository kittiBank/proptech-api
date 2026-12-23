package identity

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
	"github.com/kittiBank/proptech-api/internal/platform/session"
)

func (f *fakeRepo) FindOAuthAccount(_ context.Context, p oauth.Provider, sub string) (*OAuthAccount, error) {
	for _, a := range f.oauth {
		if a.Provider == p && a.ProviderUserID == sub {
			cp := a
			return &cp, nil
		}
	}
	return nil, nil
}

func (f *fakeRepo) OAuthAccounts(_ context.Context, userID uuid.UUID) ([]OAuthAccount, error) {
	var out []OAuthAccount
	for _, a := range f.oauth {
		if a.UserID == userID {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeRepo) CreateOAuthAccount(_ context.Context, a *OAuthAccount) error {
	for _, x := range f.oauth {
		if x.Provider == a.Provider && (x.ProviderUserID == a.ProviderUserID || x.UserID == a.UserID) {
			return ErrOAuthTaken
		}
	}
	f.oauth = append(f.oauth, *a)
	return nil
}

func (f *fakeRepo) DeleteOAuthAccounts(_ context.Context, userID uuid.UUID, ps ...oauth.Provider) error {
	var keep []OAuthAccount
	for _, a := range f.oauth {
		match := a.UserID == userID && len(ps) == 0
		for _, p := range ps {
			match = match || (a.UserID == userID && a.Provider == p)
		}
		if !match {
			keep = append(keep, a)
		}
	}
	f.oauth = keep
	return nil
}

func (f *fakeRepo) LockUser(ctx context.Context, id uuid.UUID) (*User, error) {
	return f.FindByID(ctx, id)
}

func (f *fakeSessions) List(_ context.Context, uid uuid.UUID) ([]session.Session, error) {
	return []session.Session{
		{ID: "aaaaaaaaaaaaaaaaaaaaaaaa", UserID: uid, LastSeenAt: now},
		{ID: "bbbbbbbbbbbbbbbbbbbbbbbb", UserID: uid, LastSeenAt: now},
	}, nil
}

// fakeOAuth answers every code with profile, or err.
type fakeOAuth struct {
	profile oauth.Profile
	err     error
	got     oauth.Request
}

func (f *fakeOAuth) Profile(_ context.Context, r oauth.Request) (oauth.Profile, error) {
	f.got = r
	return f.profile, f.err
}

func googleProfile() oauth.Profile {
	return oauth.Profile{UserID: "g-1", Email: "Nok@Example.com", EmailVerified: true, FirstName: "นก", LastName: "ใจดี"}
}

func verified(u *User)   { u.EmailVerifiedAt = &now }
func noPassword(u *User) { u.PasswordHash = nil }

func (f *fixture) link(t *testing.T, u *User, p oauth.Provider, sub string) {
	t.Helper()
	email := u.Email
	require.NoError(t, f.repo.CreateOAuthAccount(t.Context(), &OAuthAccount{
		ID: ids.New(), UserID: u.ID, Provider: p, ProviderUserID: sub, Email: &email,
	}))
}

// --- sign in -------------------------------------------------------------------

func TestService_OAuthLogin_newUser(t *testing.T) {
	f := newFixture(t)
	f.google.profile = googleProfile()
	res, err := f.svc.OAuthLogin(t.Context(), client, "old-token", oauth.Google, "code-1")
	require.NoError(t, err)

	assert.Equal(t, "code-1", f.google.got.Code)
	u := f.repo.users[res.User.ID]
	require.NotNil(t, u)
	assert.Equal(t, "nok@example.com", u.Email)
	assert.Nil(t, u.PasswordHash)
	assert.NotNil(t, u.EmailVerifiedAt, "the provider verified it")
	assert.Equal(t, JoinedGoogle, u.JoinedVia)
	assert.Nil(t, u.OnboardedAt)
	require.Len(t, f.repo.oauth, 1)
	assert.Equal(t, "g-1", f.repo.oauth[0].ProviderUserID)
	kinds := map[ConsentKind]bool{}
	for _, c := range f.repo.consents {
		kinds[c.Kind] = c.Granted
	}
	assert.Equal(t, map[ConsentKind]bool{ConsentTerms: true, ConsentPrivacy: true, ConsentMarketing: false}, kinds)
	assert.Empty(t, f.outbox.jobs, "verified already: no email")
	assert.True(t, res.Session.Remember)
	assert.Equal(t, []string{"old-token"}, f.sessions.deleted)

	again, err := f.svc.OAuthLogin(t.Context(), client, "", oauth.Google, "")
	require.NoError(t, err)
	assert.Equal(t, u.ID, again.User.ID, "second sign-in finds the same account")
	assert.Len(t, f.repo.users, 1)
}

func TestService_OAuthLogin_unverifiedProviderEmail(t *testing.T) {
	f := newFixture(t)
	f.google.profile = googleProfile()
	f.google.profile.EmailVerified = false
	res, err := f.svc.OAuthLogin(t.Context(), client, "", oauth.Google, "")
	require.NoError(t, err)
	assert.Nil(t, res.User.EmailVerifiedAt)
	assert.Equal(t, []mq.Payload{SendVerificationEmail{UserID: res.User.ID}}, f.outbox.jobs)
}

func TestService_OAuthLogin_missingNames(t *testing.T) {
	f := newFixture(t)
	f.line.profile = oauth.Profile{UserID: "l-1", Email: "l@example.com", EmailVerified: true}
	res, err := f.svc.OAuthLogin(t.Context(), client, "", oauth.LINE, "")
	require.NoError(t, err)
	assert.Equal(t, "ผู้ใช้", res.User.FirstName)
	assert.Equal(t, "LINE", res.User.LastName)
}

func TestService_OAuthLogin_sameEmail(t *testing.T) {
	for name, tc := range map[string]struct {
		localVerified, providerVerified, linked bool
	}{
		"both verified":       {true, true, true},
		"local unverified":    {false, true, false},
		"provider unverified": {true, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			u := f.addUser(t, "nok@example.com", "Password1")
			if tc.localVerified {
				verified(f.repo.users[u.ID])
			}
			f.google.profile = googleProfile()
			f.google.profile.EmailVerified = tc.providerVerified
			res, err := f.svc.OAuthLogin(t.Context(), client, "", oauth.Google, "")
			if tc.linked {
				require.NoError(t, err)
				assert.Equal(t, u.ID, res.User.ID)
				assert.Len(t, f.repo.oauth, 1)
				return
			}
			status, c := code(t, err)
			assert.Equal(t, http.StatusConflict, status)
			assert.Equal(t, "account_exists", c)
			assert.Empty(t, f.repo.oauth)
			assert.Empty(t, f.sessions.created)
		})
	}
}

func TestService_OAuthLogin_sameEmailOtherGoogleLinked(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "nok@example.com", "Password1", verified)
	f.link(t, u, oauth.Google, "g-other")
	f.google.profile = googleProfile()
	_, err := f.svc.OAuthLogin(t.Context(), client, "", oauth.Google, "")
	status, _ := code(t, err)
	assert.Equal(t, http.StatusConflict, status)
}

func TestService_OAuthLogin_refused(t *testing.T) {
	t.Run("bad code", func(t *testing.T) {
		f := newFixture(t)
		f.google.err = oauth.ErrInvalidCode
		_, err := f.svc.OAuthLogin(t.Context(), client, "", oauth.Google, "x")
		status, _ := code(t, err)
		assert.Equal(t, http.StatusBadRequest, status)
	})
	t.Run("provider down", func(t *testing.T) {
		f := newFixture(t)
		f.google.err = errors.New("timeout")
		_, err := f.svc.OAuthLogin(t.Context(), client, "", oauth.Google, "x")
		status, _ := code(t, err)
		assert.Equal(t, http.StatusBadGateway, status)
	})
	t.Run("unknown provider", func(t *testing.T) {
		_, err := newFixture(t).svc.OAuthLogin(t.Context(), client, "", "facebook", "")
		status, _ := code(t, err)
		assert.Equal(t, http.StatusNotFound, status)
	})
	t.Run("rate limited", func(t *testing.T) {
		_, err := newFixture(t, "auth_ip").svc.OAuthLogin(t.Context(), client, "", oauth.Google, "")
		status, _ := code(t, err)
		assert.Equal(t, http.StatusTooManyRequests, status)
	})
	t.Run("no email from provider", func(t *testing.T) {
		f := newFixture(t)
		f.line.profile = oauth.Profile{UserID: "l-2", FirstName: "a"}
		_, err := f.svc.OAuthLogin(t.Context(), client, "", oauth.LINE, "")
		status, c := code(t, err)
		assert.Equal(t, http.StatusConflict, status)
		assert.Equal(t, "email_required", c)
		assert.Empty(t, f.repo.users)
	})
	for name, mutate := range map[string]func(*User){
		"suspended": func(u *User) { u.Status = StatusSuspended },
		"deleted":   func(u *User) { u.DeletedAt = &now },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			u := f.addUser(t, "nok@example.com", "Password1", verified, mutate)
			f.link(t, u, oauth.Google, "g-1")
			f.google.profile = googleProfile()
			_, err := f.svc.OAuthLogin(t.Context(), client, "", oauth.Google, "")
			status, _ := code(t, err)
			assert.Equal(t, http.StatusForbidden, status)
			assert.Empty(t, f.sessions.created)
		})
	}
}

// --- link and unlink -------------------------------------------------------------

func TestService_LinkAccount(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "somying@example.com", "Password1", verified)
	f.google.profile = googleProfile()

	p, err := f.svc.LinkAccount(t.Context(), u.ID, "aaaaaaaaaaaaaaaaaaaaaaaa", oauth.Google, "code-1")
	require.NoError(t, err)
	assert.Equal(t, oauth.Request{Code: "code-1", EmailHint: "somying@example.com"}, f.google.got)
	require.NotNil(t, p.Linked.Google)
	assert.Equal(t, "nok@example.com", *p.Linked.Google, "the Google email, not the account's")
	assert.False(t, p.Linked.Line)
	assert.Equal(t, "somying@example.com", p.Email)
	require.Len(t, p.Devices, 2)
	assert.True(t, p.Devices[0].Current)
	assert.False(t, p.Devices[1].Current)
	assert.Less(t, len(p.Devices[0].ID), 24, "not the full session id")
	assert.True(t, p.Notifications["price_drop"].Line)

	_, err = f.svc.LinkAccount(t.Context(), u.ID, "", oauth.Google, "")
	require.NoError(t, err, "linking the same account again is fine")
	assert.Len(t, f.repo.oauth, 1)
}

func TestService_LinkAccount_conflicts(t *testing.T) {
	t.Run("used by another user", func(t *testing.T) {
		f := newFixture(t)
		f.link(t, f.addUser(t, "a@example.com", "Password1"), oauth.Google, "g-1")
		u := f.addUser(t, "b@example.com", "Password1")
		f.google.profile = googleProfile()
		_, err := f.svc.LinkAccount(t.Context(), u.ID, "", oauth.Google, "")
		status, _ := code(t, err)
		assert.Equal(t, http.StatusConflict, status)
	})
	t.Run("another Google already linked", func(t *testing.T) {
		f := newFixture(t)
		u := f.addUser(t, "b@example.com", "Password1")
		f.link(t, u, oauth.Google, "g-other")
		f.google.profile = googleProfile()
		_, err := f.svc.LinkAccount(t.Context(), u.ID, "", oauth.Google, "")
		status, _ := code(t, err)
		assert.Equal(t, http.StatusConflict, status)
	})
}

func TestService_UnlinkAccount(t *testing.T) {
	t.Run("with a password", func(t *testing.T) {
		f := newFixture(t)
		u := f.addUser(t, "b@example.com", "Password1")
		f.link(t, u, oauth.Google, "g-1")
		p, err := f.svc.UnlinkAccount(t.Context(), u.ID, "", oauth.Google)
		require.NoError(t, err)
		assert.Nil(t, p.Linked.Google)
		assert.Empty(t, f.repo.oauth)
		_, err = f.svc.UnlinkAccount(t.Context(), u.ID, "", oauth.Google)
		assert.NoError(t, err, "unlinking twice is fine")
	})
	t.Run("only sign-in method", func(t *testing.T) {
		f := newFixture(t)
		u := f.addUser(t, "b@example.com", "Password1", noPassword)
		f.link(t, u, oauth.Google, "g-1")
		_, err := f.svc.UnlinkAccount(t.Context(), u.ID, "", oauth.Google)
		status, c := code(t, err)
		assert.Equal(t, http.StatusConflict, status)
		assert.Equal(t, "last_sign_in_method", c)
		assert.Len(t, f.repo.oauth, 1)

		f.link(t, u, oauth.LINE, "l-1")
		p, err := f.svc.UnlinkAccount(t.Context(), u.ID, "", oauth.Google)
		require.NoError(t, err, "LINE still signs in")
		assert.True(t, p.Linked.Line)
	})
	t.Run("unknown provider", func(t *testing.T) {
		_, err := newFixture(t).svc.UnlinkAccount(t.Context(), ids.New(), "", "facebook")
		status, _ := code(t, err)
		assert.Equal(t, http.StatusNotFound, status)
	})
}

// Someone may register another person's email and link their own Google to it. When the real owner
// resets the password, that link must not keep working.
func TestService_ResetPassword_dropsLinksOfUnverifiedAccount(t *testing.T) {
	for name, isVerified := range map[string]bool{"unverified": false, "verified": true} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			u := f.addUser(t, "victim@example.com", "Password1")
			if isVerified {
				verified(f.repo.users[u.ID])
			}
			f.link(t, u, oauth.Google, "g-attacker")
			f.addToken(t, u, PurposeResetPassword, "raw", now.Add(1e12))
			require.NoError(t, f.svc.ResetPassword(t.Context(), client, ResetPasswordRequest{Token: "raw", Password: "NewPass99"}))
			assert.Equal(t, isVerified, len(f.repo.oauth) == 1)
		})
	}
}

// staleRepo misses the link on the first lookup, as when another request commits it right after.
type staleRepo struct{ *fakeRepo }

func (staleRepo) FindOAuthAccount(context.Context, oauth.Provider, string) (*OAuthAccount, error) {
	return nil, nil
}

func TestService_OAuthLogin_linkedByConcurrentRequest(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "nok@example.com", "Password1", verified)
	f.link(t, u, oauth.Google, "g-1")
	f.google.profile = googleProfile()
	f.svc.repo = staleRepo{f.repo}
	res, err := f.svc.OAuthLogin(t.Context(), client, "", oauth.Google, "")
	require.NoError(t, err)
	assert.Equal(t, u.ID, res.User.ID)
	assert.Len(t, f.repo.oauth, 1)
}
