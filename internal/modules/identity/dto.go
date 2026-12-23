package identity

import "encoding/json"

// RegisterRequest is POST /auth/register.
type RegisterRequest struct {
	FirstName   string `json:"firstName" validate:"required,max=80"`
	LastName    string `json:"lastName" validate:"required,max=80"`
	Email       string `json:"email" validate:"required,email,max=254"`
	Password    string `json:"password" validate:"required,max=128"`
	AcceptTerms bool   `json:"acceptTerms"`
	Marketing   bool   `json:"marketing"`
}

// LoginRequest is POST /auth/login.
type LoginRequest struct {
	Email    string `json:"email" validate:"required,max=254"`
	Password string `json:"password" validate:"required,max=128"`
	Remember bool   `json:"remember"`
}

// OAuthRequest is the optional body of POST /auth/oauth/:provider and /me/linked/:provider.
type OAuthRequest struct {
	Code string `json:"code" validate:"max=2048"`
}

// VerifyEmailRequest is POST /auth/verify-email.
type VerifyEmailRequest struct {
	Token string `json:"token" validate:"required,max=200"`
}

// ForgotPasswordRequest is POST /auth/forgot-password.
type ForgotPasswordRequest struct {
	Email string `json:"email" validate:"required,email,max=254"`
}

// ResetPasswordRequest is POST /auth/reset-password.
type ResetPasswordRequest struct {
	Token    string `json:"token" validate:"required,max=200"`
	Password string `json:"password" validate:"required,max=128"`
}

// UserDTO is the FE UserDto.
type UserDTO struct {
	ID            string          `json:"id"`
	FirstName     string          `json:"firstName"`
	LastName      string          `json:"lastName"`
	Email         string          `json:"email"`
	EmailVerified bool            `json:"emailVerified"`
	Onboarded     bool            `json:"onboarded"`
	Role          *string         `json:"role,omitempty"`
	Preferences   json.RawMessage `json:"preferences,omitempty"`
}

// ToUserDTO maps a user to the FE shape. "developer" has no FE UserRole, so it is left out.
func ToUserDTO(u *User) UserDTO {
	d := UserDTO{
		ID: u.ID.String(), FirstName: u.FirstName, LastName: u.LastName, Email: u.Email,
		EmailVerified: u.EmailVerifiedAt != nil, Onboarded: u.OnboardedAt != nil,
	}
	if u.AccountType != nil && *u.AccountType != AccountDeveloper {
		r := string(*u.AccountType)
		d.Role = &r
	}
	if len(u.Preferences) > 0 {
		d.Preferences = json.RawMessage(u.Preferences)
	}
	return d
}
