// Package oauth is the port for "sign in with" providers (Google Sign-In, LINE Login).
// Adapters: mock/ now, live/ later.
package oauth

import (
	"context"
	"errors"
)

// Provider is a sign-in provider, the FE OAuthProvider.
type Provider string

// Providers.
const (
	Google Provider = "google"
	LINE   Provider = "line"
)

// Valid reports whether p is a known provider.
func (p Provider) Valid() bool { return p == Google || p == LINE }

// ErrInvalidCode means the authorization code is unknown, used or expired.
var ErrInvalidCode = errors.New("oauth: invalid code")

// Request is what the browser brought back from the provider.
type Request struct {
	// Code is the authorization code. Empty is only for the mock, which then picks a test user.
	// A live adapter must return ErrInvalidCode for it.
	Code string
	// EmailHint is the signed-in user's email when linking. The mock uses it to pick a test user
	// when there is no code; it proves nothing about who the caller is at the provider.
	EmailHint string
}

// Profile is the provider's account.
type Profile struct {
	// UserID is the provider's stable id ("sub").
	UserID string
	// Email is empty when the user did not share it (LINE).
	Email         string
	EmailVerified bool
	FirstName     string
	LastName      string
}

// Adapter exchanges a code for the provider's account.
type Adapter interface {
	Profile(ctx context.Context, r Request) (Profile, error)
}

// Adapters is the adapter per provider.
type Adapters map[Provider]Adapter
