package mock

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/integrations"
	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
)

type memCodes map[string]string

func (m memCodes) Issue(_ context.Context, p oauth.Provider, sub string) (string, error) {
	m[string(p)+"c-"+sub] = sub
	return "c-" + sub, nil
}

func (m memCodes) Redeem(_ context.Context, p oauth.Provider, code string) (string, error) {
	sub := m[string(p)+code]
	delete(m, string(p)+code)
	return sub, nil
}

func newMock(t *testing.T, p oauth.Provider) *Provider {
	t.Helper()
	m, err := New(p, memCodes{})
	require.NoError(t, err)
	return m
}

func TestProvider_defaultUser(t *testing.T) {
	for p, email := range map[oauth.Provider]string{oauth.Google: "google.user@example.com", oauth.LINE: "line.user@example.com"} {
		ctx := integrations.WithMockTracking(t.Context())
		got, err := newMock(t, p).Profile(ctx, oauth.Request{})
		require.NoError(t, err)
		assert.Equal(t, email, got.Email, "same test user as the FE mock")
		assert.True(t, got.EmailVerified)
		assert.Equal(t, "ผู้ใช้", got.FirstName)
		assert.NotEmpty(t, got.LastName)
		assert.True(t, integrations.UsedMock(ctx))
	}
}

func TestProvider_codeIsSingleUse(t *testing.T) {
	m := newMock(t, oauth.Google)
	second := m.Accounts()[1]
	code, err := m.IssueCode(t.Context(), second.UserID)
	require.NoError(t, err)

	got, err := m.Profile(t.Context(), oauth.Request{Code: code})
	require.NoError(t, err)
	assert.Equal(t, second, got)
	_, err = m.Profile(t.Context(), oauth.Request{Code: code})
	assert.ErrorIs(t, err, oauth.ErrInvalidCode)
	_, err = m.IssueCode(t.Context(), "nobody")
	assert.Error(t, err)
}

func TestProvider_emailHint(t *testing.T) {
	m := newMock(t, oauth.Google)
	known, err := m.Profile(t.Context(), oauth.Request{EmailHint: "Somying@example.com"})
	require.NoError(t, err)
	assert.Contains(t, m.Accounts(), known)

	a, err := m.Profile(t.Context(), oauth.Request{EmailHint: "a@example.com"})
	require.NoError(t, err)
	b, err := m.Profile(t.Context(), oauth.Request{EmailHint: "b@example.com"})
	require.NoError(t, err)
	assert.Equal(t, "a@example.com", a.Email)
	assert.NotEqual(t, a.UserID, b.UserID)
}

func TestNew_unknownProvider(t *testing.T) {
	_, err := New("facebook", memCodes{})
	assert.Error(t, err)
}
