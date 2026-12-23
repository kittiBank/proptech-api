// Package mock is the fake Google Sign-In and LINE Login: fixed test users, and one-time codes
// handed out by the consent page GET /v1/dev/oauth/:provider.
package mock

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/kittiBank/proptech-api/internal/integrations"
	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
)

//go:embed fixtures/*.json
var fixtures embed.FS

// googleUser is Google's OpenID userinfo response.
type googleUser struct {
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
	GivenName     string `json:"given_name"`
	FamilyName    string `json:"family_name"`
}

// lineUser is LINE's "verify ID token" response. LINE has one display name and no verified flag.
type lineUser struct {
	Iss   string `json:"iss"`
	Sub   string `json:"sub"`
	Aud   string `json:"aud"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Codes keeps the one-time codes between the consent page and sign-in (CodeStore).
type Codes interface {
	Issue(ctx context.Context, p oauth.Provider, userID string) (string, error)
	// Redeem returns the code's user and uses the code up, or "" when it is unknown or expired.
	Redeem(ctx context.Context, p oauth.Provider, code string) (string, error)
}

// Provider is the mock adapter of one sign-in provider.
type Provider struct {
	name     oauth.Provider
	accounts []oauth.Profile
	codes    Codes
}

// New returns the mock for p with its fixture users.
func New(p oauth.Provider, codes Codes) (*Provider, error) {
	m := &Provider{name: p, codes: codes}
	switch p {
	case oauth.Google:
		users, err := integrations.LoadFixture[[]googleUser](fixtures, "google")
		if err != nil {
			return nil, err
		}
		for _, u := range users {
			m.accounts = append(m.accounts, oauth.Profile{
				UserID: u.Sub, Email: u.Email, EmailVerified: u.EmailVerified, FirstName: u.GivenName, LastName: u.FamilyName,
			})
		}
	case oauth.LINE:
		users, err := integrations.LoadFixture[[]lineUser](fixtures, "line")
		if err != nil {
			return nil, err
		}
		for _, u := range users {
			first, last, _ := strings.Cut(u.Name, " ")
			m.accounts = append(m.accounts, oauth.Profile{
				UserID: u.Sub, Email: u.Email, EmailVerified: u.Email != "", FirstName: first, LastName: last,
			})
		}
	default:
		return nil, fmt.Errorf("oauth mock: unknown provider %q", p)
	}
	if len(m.accounts) == 0 {
		return nil, fmt.Errorf("oauth mock: no %s test users", p)
	}
	return m, nil
}

// Accounts lists the test users; the first is the default.
func (m *Provider) Accounts() []oauth.Profile { return m.accounts }

// IssueCode returns a one-time code that signs in as the test user.
func (m *Provider) IssueCode(ctx context.Context, userID string) (string, error) {
	if _, ok := m.find(userID); !ok {
		return "", fmt.Errorf("oauth mock: unknown %s user", m.name)
	}
	return m.codes.Issue(ctx, m.name, userID)
}

// Profile redeems a consent page code. Without a code it returns the account with the hinted email
// (linking, like the FE mock: the user's own email), or the default test user (sign-in).
func (m *Provider) Profile(ctx context.Context, r oauth.Request) (oauth.Profile, error) {
	integrations.MarkMock(ctx)
	if r.Code != "" {
		id, err := m.codes.Redeem(ctx, m.name, r.Code)
		if err != nil {
			return oauth.Profile{}, err
		}
		if p, ok := m.find(id); ok {
			return p, nil
		}
		return oauth.Profile{}, oauth.ErrInvalidCode
	}
	if r.EmailHint == "" {
		return m.accounts[0], nil
	}
	email := strings.ToLower(r.EmailHint)
	for _, a := range m.accounts {
		if a.Email == email {
			return a, nil
		}
	}
	sum := sha256.Sum256([]byte(email))
	return oauth.Profile{UserID: "mock-" + hex.EncodeToString(sum[:12]), Email: email, EmailVerified: true}, nil
}

func (m *Provider) find(userID string) (oauth.Profile, bool) {
	for _, a := range m.accounts {
		if a.UserID == userID {
			return a, true
		}
	}
	return oauth.Profile{}, false
}
