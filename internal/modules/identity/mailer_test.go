package identity

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/clock"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/mail"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
)

type fakeSender struct {
	sent []mail.Message
	err  error
}

func (f *fakeSender) Send(_ context.Context, m mail.Message) error {
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, m)
	return nil
}

func message(t *testing.T, p mq.Payload) mq.Message {
	t.Helper()
	m, err := mq.NewMessage(ids.New(), now, p)
	require.NoError(t, err)
	return m
}

func newMailerFixture(t *testing.T) (*Mailer, *fixture, *fakeSender) {
	t.Helper()
	f := newFixture(t)
	s := &fakeSender{}
	return NewMailer(f.repo, s, clock.NewFake(now), testServiceConfig()), f, s
}

// linkToken returns the token query parameter of the link to path in the email text.
func linkToken(t *testing.T, m mail.Message, path string) string {
	t.Helper()
	i := strings.Index(m.Text, "http://localhost:3000"+path+"?token=")
	require.GreaterOrEqual(t, i, 0, m.Text)
	u, err := url.Parse(strings.Fields(m.Text[i:])[0])
	require.NoError(t, err)
	return u.Query().Get("token")
}

func TestMailer_verificationEmail(t *testing.T) {
	m, f, s := newMailerFixture(t)
	u := f.addUser(t, "v@example.com", "Password1")
	f.addToken(t, u, PurposeVerifyEmail, "older", now.Add(time.Hour))

	require.NoError(t, m.handleVerification(t.Context(), message(t, SendVerificationEmail{UserID: u.ID})))
	require.Len(t, s.sent, 1)
	sent := s.sent[0]
	assert.Equal(t, "v@example.com", sent.To)
	assert.Contains(t, sent.Subject, "ยืนยันอีเมล")
	assert.Contains(t, sent.Text, "สมหญิง")
	assert.Contains(t, sent.Text, "48 ชั่วโมง")
	assert.Contains(t, sent.HTML, `href="http://localhost:3000/verify-email?token=`)

	tok := linkToken(t, sent, "/verify-email")
	assert.GreaterOrEqual(t, len(tok), 43, "256-bit token")
	stored := f.repo.tokens[HashToken(tok)]
	require.NotNil(t, stored, "only the hash is stored")
	assert.Equal(t, PurposeVerifyEmail, stored.Purpose)
	assert.Equal(t, now.Add(48*time.Hour), stored.ExpiresAt)
	assert.NotNil(t, f.repo.tokens[HashToken("older")].UsedAt, "older links voided")

	_, err := f.svc.VerifyEmail(t.Context(), client, tok)
	require.NoError(t, err, "the emailed link verifies the account")
}

func TestMailer_verificationSkipsVerifiedOrGone(t *testing.T) {
	m, f, s := newMailerFixture(t)
	verified := f.addUser(t, "a@example.com", "Password1", func(u *User) { u.EmailVerifiedAt = &now })
	deleted := f.addUser(t, "b@example.com", "Password1", func(u *User) { u.DeletedAt = &now })
	for _, id := range []uuid.UUID{verified.ID, deleted.ID, ids.New()} {
		require.NoError(t, m.handleVerification(t.Context(), message(t, SendVerificationEmail{UserID: id})))
	}
	assert.Empty(t, s.sent)
	assert.Empty(t, f.repo.tokens)
}

func TestMailer_resetEmail(t *testing.T) {
	m, f, s := newMailerFixture(t)
	u := f.addUser(t, "r@example.com", "Password1")
	require.NoError(t, m.handleReset(t.Context(), message(t, SendPasswordReset{UserID: u.ID})))
	require.Len(t, s.sent, 1)
	assert.Contains(t, s.sent[0].Text, "60 นาที")
	tok := linkToken(t, s.sent[0], "/reset-password")
	stored := f.repo.tokens[HashToken(tok)]
	require.NotNil(t, stored)
	assert.Equal(t, PurposeResetPassword, stored.Purpose)
	assert.Equal(t, now.Add(time.Hour), stored.ExpiresAt)

	require.NoError(t, f.svc.ResetPassword(t.Context(), client, ResetPasswordRequest{Token: tok, Password: "NewPass99"}))
}

func TestMailer_resetSkipsBlocked(t *testing.T) {
	m, f, s := newMailerFixture(t)
	u := f.addUser(t, "b@example.com", "Password1", func(u *User) { u.Status = StatusBanned })
	require.NoError(t, m.handleReset(t.Context(), message(t, SendPasswordReset{UserID: u.ID})))
	assert.Empty(t, s.sent)
}

func TestMailer_sendFailureIsRetried(t *testing.T) {
	m, f, s := newMailerFixture(t)
	s.err = errors.New("smtp down")
	u := f.addUser(t, "v@example.com", "Password1")
	err := m.handleVerification(t.Context(), message(t, SendVerificationEmail{UserID: u.ID}))
	require.Error(t, err, "returned so the runner retries (the token insert rolls back with it)")
	assert.NotContains(t, err.Error(), "v@example.com")
}

func TestMailer_badPayload(t *testing.T) {
	m, _, _ := newMailerFixture(t)
	msg := message(t, SendVerificationEmail{})
	msg.Data = []byte(`{"userId":"nope"}`)
	assert.Error(t, m.handleVerification(t.Context(), msg))
}

func TestMailer_consumers(t *testing.T) {
	m, _, _ := newMailerFixture(t)
	var queues []string
	for _, c := range m.Consumers() {
		queues = append(queues, c.Queue)
	}
	assert.Equal(t, []string{"jobs.user.send_verification_email", "jobs.user.send_password_reset"}, queues)
}

func TestDurationTH(t *testing.T) {
	assert.Equal(t, "48 ชั่วโมง", durationTH(48*time.Hour))
	assert.Equal(t, "60 นาที", durationTH(time.Hour), "short links read better in minutes")
	assert.Equal(t, "90 นาที", durationTH(90*time.Minute))
}
