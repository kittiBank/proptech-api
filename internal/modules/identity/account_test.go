package identity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/modules/notification"
	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
)

// --- fakes -------------------------------------------------------------------

func (f *fakeRepo) SaveUser(_ context.Context, u *User, _ ...string) error {
	cp := *u
	f.users[u.ID] = &cp
	return nil
}

func (f *fakeRepo) MarkPhoneVerified(_ context.Context, id uuid.UUID, phone string, at time.Time) (bool, error) {
	u := f.users[id]
	if u.Phone == nil || *u.Phone != phone {
		return false, nil
	}
	u.PhoneVerifiedAt = &at
	return true, nil
}

func (f *fakeRepo) DeleteTokens(_ context.Context, id uuid.UUID) error {
	for h, t := range f.tokens {
		if t.UserID == id {
			delete(f.tokens, h)
		}
	}
	return nil
}

func (f *fakeRepo) Consents(_ context.Context, id uuid.UUID) ([]UserConsent, error) {
	return slices.DeleteFunc(slices.Clone(f.consents), func(c UserConsent) bool { return c.UserID != id }), nil
}

func (f *fakeRepo) ClosedUsers(_ context.Context, before time.Time, limit int) ([]uuid.UUID, error) {
	var out []uuid.UUID
	for id, u := range f.users {
		if u.DeletedAt != nil && u.DeletedAt.Before(before) && u.AnonymisedAt == nil && len(out) < limit {
			out = append(out, id)
		}
	}
	return out, nil
}

func (f *fakeRepo) SaveExport(_ context.Context, e *DataExport) error {
	if f.exports == nil {
		f.exports = map[uuid.UUID]*DataExport{}
	}
	cp := *e
	f.exports[e.ID] = &cp
	return nil
}

func (f *fakeRepo) FindExport(_ context.Context, id uuid.UUID) (*DataExport, error) {
	if e := f.exports[id]; e != nil {
		cp := *e
		return &cp, nil
	}
	return nil, nil
}

func (f *fakeRepo) Exports(_ context.Context, userID uuid.UUID) ([]DataExport, error) {
	var out []DataExport
	for _, e := range f.exports {
		if e.UserID == userID {
			out = append(out, *e)
		}
	}
	return out, nil
}

func (f *fakeRepo) DeleteExports(_ context.Context, userID uuid.UUID) error {
	for id, e := range f.exports {
		if e.UserID == userID {
			delete(f.exports, id)
		}
	}
	return nil
}

func (f *fakeOutbox) Event(ctx context.Context, p mq.Payload) error { return f.Job(ctx, p) }

func (f *fakeOutbox) Delayed(_ context.Context, p mq.Payload, d time.Duration) error {
	f.delayed = append(f.delayed, delayedJob{p, d})
	return nil
}

type delayedJob struct {
	job   mq.Payload
	after time.Duration
}

// fakeFiles is object storage: "bucket/key" → content.
type fakeFiles struct {
	objects map[string][]byte
	err     error
}

func (f *fakeFiles) Put(_ context.Context, bucket, key string, r io.Reader, _ int64, _ string) error {
	if f.err != nil {
		return f.err
	}
	b, err := io.ReadAll(r)
	f.objects[bucket+"/"+key] = b
	return err
}

func (f *fakeFiles) Remove(_ context.Context, bucket, key string) error {
	delete(f.objects, bucket+"/"+key)
	return f.err
}

func (f *fakeFiles) PublicObjectURL(bucket, key string) string {
	return "http://files/" + bucket + "/" + key
}

func (f *fakeFiles) PresignGet(_ context.Context, bucket, key string, ttl time.Duration) (*url.URL, error) {
	return url.Parse("http://files/" + bucket + "/" + key + "?ttl=" + ttl.String())
}

type fakePrefs struct {
	saved  map[uuid.UUID]notification.Matrix
	erased []uuid.UUID
}

func (f *fakePrefs) Preferences(_ context.Context, u uuid.UUID) (notification.Matrix, error) {
	if m := f.saved[u]; m != nil {
		return m, nil
	}
	return notification.Matrix{notification.TopicMessage: {Email: true}, notification.TopicPriceDrop: {Line: true}}, nil
}

func (f *fakePrefs) Update(_ context.Context, u uuid.UUID, m notification.Matrix) error {
	f.saved[u] = m
	return nil
}

func (f *fakePrefs) DataName() string { return "notification_preferences" }

func (f *fakePrefs) ExportUserData(ctx context.Context, u uuid.UUID) (any, error) {
	return f.Preferences(ctx, u)
}

func (f *fakePrefs) EraseUserData(_ context.Context, u uuid.UUID) error {
	f.erased = append(f.erased, u)
	return nil
}

type fakeSMS struct {
	to, text string
	err      error
}

func (f *fakeSMS) Send(_ context.Context, to, text string) error {
	f.to, f.text = to, text
	return f.err
}

// fakeOTP knows one code, 123456, for the last subject.
type fakeOTP struct{ key, subject string }

func (f *fakeOTP) Issue(_ context.Context, key, subject string) (string, error) {
	f.key, f.subject = key, subject
	return "123456", nil
}

func (f *fakeOTP) Verify(_ context.Context, key, subject, code string) (bool, error) {
	return f.key == key && f.subject == subject && code == "123456", nil
}

func ptr[T any](v T) *T { return &v }

func withPhone(p string, verifiedAt *time.Time) func(*User) {
	return func(u *User) { u.Phone, u.PhoneVerifiedAt = &p, verifiedAt }
}

func fieldsOf(t *testing.T, err error) map[string]string {
	t.Helper()
	ae, ok := apperr.As(err)
	require.True(t, ok, "want *apperr.Error, got %v", err)
	require.Equal(t, "validation_failed", ae.Code)
	return ae.Fields
}

// --- profile -------------------------------------------------------------------

func TestService_UpdateProfile(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "a@example.com", "Password1", withPhone("0812345678", &now))

	p, err := f.svc.UpdateProfile(t.Context(), u.ID, "s", UpdateProfileRequest{
		FirstName: ptr(" นก "), LineID: ptr(" nok.th "), Language: ptr("en"), Phone: ptr("081-234 5678"),
	})
	require.NoError(t, err)
	assert.Equal(t, "นก", p.FirstName)
	assert.Equal(t, "ใจดี", p.LastName, "left alone")
	assert.Equal(t, "nok.th", *p.LineID)
	assert.Equal(t, "en", p.Language)
	assert.True(t, p.PhoneVerified, "the same number, written differently, stays verified")
	assert.Empty(t, f.repo.consents)

	p, err = f.svc.UpdateProfile(t.Context(), u.ID, "s", UpdateProfileRequest{Phone: ptr("0899999999"), LineID: ptr("")})
	require.NoError(t, err)
	assert.Equal(t, "0899999999", *p.Phone)
	assert.False(t, p.PhoneVerified, "a new number must be verified again")
	assert.Nil(t, p.LineID)

	p, err = f.svc.UpdateProfile(t.Context(), u.ID, "s", UpdateProfileRequest{Phone: ptr("")})
	require.NoError(t, err)
	assert.Nil(t, p.Phone)
}

func TestService_UpdateProfile_invalid(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "a@example.com", "Password1")
	_, err := f.svc.UpdateProfile(t.Context(), u.ID, "s", UpdateProfileRequest{
		FirstName: ptr("  "), LastName: ptr(""), Phone: ptr("12345"), LineID: ptr("ไลน์"), AvatarURL: Nullable[string]{Set: true, Value: ptr("x")},
	})
	got := fieldsOf(t, err)
	for _, k := range []string{"firstName", "lastName", "phone", "lineId", "avatarUrl"} {
		assert.Contains(t, got, k)
	}
	assert.Equal(t, "สมหญิง", f.repo.users[u.ID].FirstName, "nothing saved")
}

func TestService_UpdateProfile_marketingConsentAndNotifications(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "a@example.com", "Password1")
	on := UpdateProfileRequest{
		MarketingOptIn: ptr(true),
		Notifications:  map[string]ChannelsRequest{"message": {Email: ptr(false), Line: ptr(true), Web: ptr(true)}},
	}
	for range 2 {
		p, err := f.svc.UpdateProfile(t.Context(), u.ID, "s", on)
		require.NoError(t, err)
		assert.True(t, p.MarketingOptIn)
		assert.Equal(t, notification.Channels{Line: true, Web: true}, p.Notifications[notification.TopicMessage])
	}
	require.Len(t, f.repo.consents, 1, "recorded once, only when it changes")
	c := f.repo.consents[0]
	assert.Equal(t, []any{ConsentMarketing, true, "2026-11"}, []any{c.Kind, c.Granted, c.Version})

	_, err := f.svc.UpdateProfile(t.Context(), u.ID, "s", UpdateProfileRequest{MarketingOptIn: ptr(false)})
	require.NoError(t, err)
	require.Len(t, f.repo.consents, 2)
	assert.False(t, f.repo.consents[1].Granted)
}

func TestService_UpdateProfile_avatar(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "a@example.com", "Password1")
	set := func(v *string) (*ProfileDTO, error) {
		return f.svc.UpdateProfile(t.Context(), u.ID, "s", UpdateProfileRequest{AvatarURL: Nullable[string]{Set: true, Value: v}})
	}
	photo := dataURL("image/png", pngPhoto(t))

	p, err := set(&photo)
	require.NoError(t, err)
	require.NotNil(t, p.AvatarURL)
	first := *p.AvatarURL
	assert.Contains(t, first, "http://files/photos/avatars/")
	assert.NotContains(t, first, u.ID.String(), "a public URL doesn't give the user id away")
	assert.Len(t, f.files.objects, 1)

	p, err = set(&photo)
	require.NoError(t, err)
	assert.NotEqual(t, first, *p.AvatarURL, "a new URL, so browsers don't show the cached photo")
	assert.Len(t, f.files.objects, 1, "the old photo is deleted")

	p, err = set(nil)
	require.NoError(t, err)
	assert.Nil(t, p.AvatarURL)
	assert.Empty(t, f.files.objects)

	f.files.err = errors.New("minio down")
	_, err = set(&photo)
	require.Error(t, err)
	assert.Nil(t, f.repo.users[u.ID].AvatarKey)
}

func TestUpdateProfileRequest_avatarNullOrAbsent(t *testing.T) {
	for body, want := range map[string]Nullable[string]{
		`{}`:                 {},
		`{"avatarUrl":null}`: {Set: true},
		`{"avatarUrl":"x"}`:  {Set: true, Value: ptr("x")},
	} {
		var r UpdateProfileRequest
		require.NoError(t, json.Unmarshal([]byte(body), &r))
		assert.Equal(t, want, r.AvatarURL, body)
	}
}

// --- onboarding ------------------------------------------------------------------

func TestService_CompleteOnboarding(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "a@example.com", "Password1")
	got, err := f.svc.CompleteOnboarding(t.Context(), u.ID, OnboardingRequest{})
	require.NoError(t, err)
	assert.NotNil(t, got.OnboardedAt, "skipping the questions also finishes onboarding")
	assert.Nil(t, got.AccountType)

	f.clk.Advance(time.Hour)
	got, err = f.svc.CompleteOnboarding(t.Context(), u.ID, OnboardingRequest{Role: "owner", Preferences: &PreferencesRequest{
		Intent: "buy", Types: []string{"condo"}, Lines: []string{}, Alerts: &AlertsRequest{Email: true},
	}})
	require.NoError(t, err)
	assert.Equal(t, now, *got.OnboardedAt, "the first time counts")
	assert.Equal(t, AccountOwner, *got.AccountType)
	assert.JSONEq(t, `{"intent":"buy","types":["condo"],"lines":[],"alerts":{"email":true,"line":false}}`, string(got.Preferences))

	got, err = f.svc.CompleteOnboarding(t.Context(), u.ID, OnboardingRequest{})
	require.NoError(t, err)
	assert.Equal(t, AccountOwner, *got.AccountType, "left alone when not sent")
	assert.NotEmpty(t, got.Preferences)
}

// --- password --------------------------------------------------------------------

func TestService_ChangePassword(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "nok@example.com", "Password1")
	f.addToken(t, u, PurposeResetPassword, "open-link", now.Add(time.Hour))

	require.NoError(t, f.svc.ChangePassword(t.Context(), u.ID, "this-device", ChangePasswordRequest{"Password1", "NewPass99"}))
	ok, _, err := f.hasher.Verify("NewPass99", *f.repo.users[u.ID].PasswordHash)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, now, *f.repo.users[u.ID].PasswordChangedAt)
	assert.Equal(t, map[uuid.UUID]string{u.ID: "this-device"}, f.sessions.ended, "other devices signed out")
	assert.NotNil(t, f.repo.tokens[HashToken("open-link")].UsedAt, "open reset links stop working")
}

func TestService_ChangePassword_refused(t *testing.T) {
	for name, tc := range map[string]struct {
		in     ChangePasswordRequest
		mutate func(*User)
		status int
		code   string
	}{
		"wrong current":     {ChangePasswordRequest{"nope12345", "NewPass99"}, nil, 400, "bad_request"},
		"weak":              {ChangePasswordRequest{"Password1", "short"}, nil, 422, "validation_failed"},
		"contains email":    {ChangePasswordRequest{"Password1", "somchai99"}, nil, 422, "validation_failed"},
		"same as before":    {ChangePasswordRequest{"Password1", "Password1"}, nil, 422, "validation_failed"},
		"no password (SSO)": {ChangePasswordRequest{"Password1", "NewPass99"}, noPassword, 409, "password_not_set"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			var ms []func(*User)
			if tc.mutate != nil {
				ms = append(ms, tc.mutate)
			}
			u := f.addUser(t, "somchai@example.com", "Password1", ms...)
			status, c := code(t, f.svc.ChangePassword(t.Context(), u.ID, "tok", tc.in))
			assert.Equal(t, []any{tc.status, tc.code}, []any{status, c})
			assert.Empty(t, f.sessions.ended)
		})
	}

	f := newFixture(t, "password_change")
	u := f.addUser(t, "somchai@example.com", "Password1")
	status, _ := code(t, f.svc.ChangePassword(t.Context(), u.ID, "tok", ChangePasswordRequest{"Password1", "NewPass99"}))
	assert.Equal(t, http.StatusTooManyRequests, status, "a stolen session can't guess the password")
}

// --- phone -----------------------------------------------------------------------

func TestService_phoneOTP(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "a@example.com", "Password1")
	status, _ := code(t, f.svc.SendPhoneOTP(t.Context(), u.ID))
	assert.Equal(t, http.StatusBadRequest, status, "no phone yet")

	f.repo.users[u.ID].Phone = ptr("0812345678")
	require.NoError(t, f.svc.SendPhoneOTP(t.Context(), u.ID))
	assert.Equal(t, "0812345678", f.sms.to)
	assert.Contains(t, f.sms.text, "123456")

	_, err := f.svc.VerifyPhone(t.Context(), u.ID, "s", "999999")
	status, _ = code(t, err)
	assert.Equal(t, http.StatusBadRequest, status)

	f.repo.users[u.ID].Phone = ptr("0899999999")
	_, err = f.svc.VerifyPhone(t.Context(), u.ID, "s", "123456")
	status, _ = code(t, err)
	assert.Equal(t, http.StatusBadRequest, status, "the code went to the old number")

	require.NoError(t, f.svc.SendPhoneOTP(t.Context(), u.ID))
	p, err := f.svc.VerifyPhone(t.Context(), u.ID, "s", "123456")
	require.NoError(t, err)
	assert.True(t, p.PhoneVerified)

	f.sms.err = errors.New("provider down for 0899999999")
	status, _ = code(t, f.svc.SendPhoneOTP(t.Context(), u.ID))
	assert.Equal(t, http.StatusBadGateway, status)
}

func TestService_SendPhoneOTP_rateLimited(t *testing.T) {
	f := newFixture(t, "otp_send")
	u := f.addUser(t, "a@example.com", "Password1", withPhone("0812345678", nil))
	status, _ := code(t, f.svc.SendPhoneOTP(t.Context(), u.ID))
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.Empty(t, f.sms.to)
}

// --- devices, export, delete -------------------------------------------------------

func TestService_RevokeOtherSessions(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "a@example.com", "Password1")
	require.NoError(t, f.svc.RevokeOtherSessions(t.Context(), u.ID, "this-device"))
	assert.Equal(t, map[uuid.UUID]string{u.ID: "this-device"}, f.sessions.ended)
}

func TestService_RequestDataExport(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "a@example.com", "Password1")
	id, err := f.svc.RequestDataExport(t.Context(), u.ID)
	require.NoError(t, err)
	assert.Equal(t, ExportPending, f.repo.exports[id].Status)
	assert.Equal(t, []mq.Payload{BuildDataExport{ExportID: id}}, f.outbox.jobs)

	again, err := f.svc.RequestDataExport(t.Context(), u.ID)
	require.NoError(t, err)
	assert.Equal(t, id, again, "one is already on its way")
	assert.Len(t, f.outbox.jobs, 1)

	f.clk.Advance(25 * time.Hour)
	later, err := f.svc.RequestDataExport(t.Context(), u.ID)
	require.NoError(t, err)
	assert.NotEqual(t, id, later, "a stuck export doesn't block new ones forever")

	limited := newFixture(t, "data_export")
	u = limited.addUser(t, "a@example.com", "Password1")
	_, err = limited.svc.RequestDataExport(t.Context(), u.ID)
	status, _ := code(t, err)
	assert.Equal(t, http.StatusTooManyRequests, status)
}

func TestService_DeleteAccount(t *testing.T) {
	f := newFixture(t)
	u := f.addUser(t, "a@example.com", "Password1")
	f.link(t, u, oauth.Google, "g-1")
	f.addToken(t, u, PurposeResetPassword, "open-link", now.Add(time.Hour))

	require.NoError(t, f.svc.DeleteAccount(t.Context(), u.ID))
	got := f.repo.users[u.ID]
	assert.Equal(t, now, *got.DeletedAt)
	assert.Equal(t, "a@example.com", got.Email, "kept until the grace period ends")
	assert.Empty(t, f.repo.oauth, "that Google account can sign up again")
	assert.Empty(t, f.repo.tokens)
	assert.Equal(t, map[uuid.UUID]string{u.ID: ""}, f.sessions.ended, "signed out everywhere")
	assert.Equal(t, []mq.Payload{UserDeleted{UserID: u.ID}}, f.outbox.jobs)

	f.addUser(t, "a@example.com", "Password1") // the email is free again
}

func (f *fakeRepo) UsersByID(_ context.Context, ids []uuid.UUID) ([]User, error) {
	var out []User
	for _, id := range ids {
		if u, ok := f.users[id]; ok {
			out = append(out, *u)
		}
	}
	return out, nil
}

func (f *fakeRepo) AgentProfiles(_ context.Context, userIDs []uuid.UUID) ([]AgentProfile, error) {
	var out []AgentProfile
	for _, a := range f.agents {
		if slices.Contains(userIDs, a.UserID) {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeRepo) AgentProfileBySlug(_ context.Context, slug string) (*AgentProfile, error) {
	for _, a := range f.agents {
		if a.Slug == slug {
			return &a, nil
		}
	}
	return nil, nil
}

func (f *fakeRepo) DeleteAgentProfile(_ context.Context, userID uuid.UUID) error {
	f.agents = slices.DeleteFunc(f.agents, func(a AgentProfile) bool { return a.UserID == userID })
	return nil
}
