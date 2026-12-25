package identity

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/mq"
)

func newPrivacyFixture(t *testing.T) (*Privacy, *fixture, *fakeSender) {
	t.Helper()
	m, f, s := newMailerFixture(t)
	return NewPrivacy(f.repo, f.outbox, f.files, m, []DataOwner{f.prefs}, f.clk, testServiceConfig()), f, s
}

func unzip(t *testing.T, b []byte) map[string]string {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	require.NoError(t, err)
	out := map[string]string{}
	for _, zf := range r.File {
		rc, err := zf.Open()
		require.NoError(t, err)
		c, err := io.ReadAll(rc)
		require.NoError(t, err)
		out[zf.Name] = string(c)
	}
	return out
}

func TestPrivacy_export(t *testing.T) {
	p, f, s := newPrivacyFixture(t)
	u := f.addUser(t, "a@example.com", "Password1", withPhone("0812345678", nil))
	f.link(t, u, oauth.Google, "g-1")
	id, err := f.svc.RequestDataExport(t.Context(), u.ID)
	require.NoError(t, err)
	// Closing the account right after asking must not lose the copy.
	require.NoError(t, f.svc.DeleteAccount(t.Context(), u.ID))

	msg := message(t, BuildDataExport{ExportID: id})
	require.NoError(t, p.handleExport(t.Context(), msg))
	e := f.repo.exports[id]
	assert.Equal(t, ExportReady, e.Status)
	assert.Equal(t, now.Add(72*time.Hour), *e.ExpiresAt)
	files := unzip(t, f.files.objects["exports/"+*e.ObjectKey])
	assert.Contains(t, files["account.json"], "a@example.com")
	assert.Contains(t, files["account.json"], "0812345678")
	assert.NotContains(t, files["account.json"], *u.PasswordHash)
	assert.NotContains(t, files["account.json"], "argon2")
	assert.Contains(t, files["notification_preferences.json"], "message")

	require.Len(t, s.sent, 1)
	assert.Equal(t, "a@example.com", s.sent[0].To)
	assert.Contains(t, s.sent[0].Text, "http://files/exports/")
	assert.Contains(t, s.sent[0].Text, "72 ชั่วโมง")
	assert.NotContains(t, s.sent[0].Text, "ครั้งเดียว", "the link can be used more than once")
	assert.Equal(t, []delayedJob{{ExpireDataExport{ExportID: id}, 72 * time.Hour}}, f.outbox.delayed)

	require.NoError(t, p.handleExport(t.Context(), msg))
	assert.Len(t, s.sent, 1, "not sent twice")

	require.NoError(t, p.handleExportExpired(t.Context(), message(t, ExpireDataExport{ExportID: id})))
	assert.Equal(t, ExportExpired, f.repo.exports[id].Status)
	assert.Nil(t, f.repo.exports[id].ObjectKey)
	assert.Empty(t, f.files.objects, "file deleted when the link ends")
}

func TestPrivacy_export_skipsAndRetries(t *testing.T) {
	p, f, s := newPrivacyFixture(t)
	require.NoError(t, p.handleExport(t.Context(), message(t, BuildDataExport{ExportID: ids.New()})), "export gone")

	u := f.addUser(t, "a@example.com", "Password1")
	id, err := f.svc.RequestDataExport(t.Context(), u.ID)
	require.NoError(t, err)
	s.err = errors.New("smtp down")
	require.Error(t, p.handleExport(t.Context(), message(t, BuildDataExport{ExportID: id})), "retried by the queue")

	f.repo.users[u.ID].AnonymisedAt = &now
	s.err = nil
	require.NoError(t, p.handleExport(t.Context(), message(t, BuildDataExport{ExportID: id})))
	assert.Empty(t, s.sent)
}

func TestPrivacy_sweepAndAnonymise(t *testing.T) {
	p, f, _ := newPrivacyFixture(t)
	closed := func(email string, daysAgo int) uuid.UUID {
		at := now.AddDate(0, 0, -daysAgo)
		return f.addUser(t, email, "Password1", withPhone("0812345678", &now), func(u *User) {
			u.DeletedAt, u.LineID, u.Preferences, u.AvatarKey = &at, ptr("nok"), JSONB(`{}`), ptr("avatars/x.jpg")
		}).ID
	}
	old, recent := closed("old@example.com", 31), closed("recent@example.com", 29)
	active := f.addUser(t, "active@example.com", "Password1").ID
	key := "u/e.zip"
	require.NoError(t, f.repo.SaveExport(t.Context(), &DataExport{ID: ids.New(), UserID: old, Status: ExportReady, ObjectKey: &key}))
	f.files.objects["photos/avatars/x.jpg"], f.files.objects["exports/"+key] = nil, nil

	require.NoError(t, p.handleSweep(t.Context(), message(t, SweepClosedAccounts{})))
	assert.Equal(t, []mq.Payload{AnonymiseUser{UserID: old}}, f.outbox.jobs, "one job per account past the grace period")

	for _, id := range []uuid.UUID{old, recent, active, ids.New()} {
		for range 2 {
			require.NoError(t, p.handleAnonymise(t.Context(), message(t, AnonymiseUser{UserID: id})))
		}
	}
	u := f.repo.users[old]
	assert.Equal(t, now, *u.AnonymisedAt)
	assert.NotContains(t, u.Email, "old@")
	assert.NotEqual(t, "สมหญิง", u.FirstName)
	assert.Equal(t, []any{(*string)(nil), (*string)(nil), (*string)(nil), (*string)(nil), JSONB(nil)},
		[]any{u.Phone, u.LineID, u.PasswordHash, u.AvatarKey, u.Preferences})
	assert.Empty(t, f.files.objects, "photo and exports deleted")
	assert.Empty(t, f.repo.exports)
	assert.Equal(t, []uuid.UUID{old}, f.prefs.erased)
	assert.Equal(t, "recent@example.com", f.repo.users[recent].Email, "still in the grace period")
	assert.Equal(t, "active@example.com", f.repo.users[active].Email, "never touches an open account")
}
