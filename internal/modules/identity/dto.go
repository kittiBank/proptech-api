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

// Nullable tells a field that was left out (Set false) from one sent as null (Set, Value nil).
type Nullable[T any] struct {
	Set   bool
	Value *T
}

// UnmarshalJSON is only called when the field is in the body.
func (n *Nullable[T]) UnmarshalJSON(b []byte) error {
	n.Set = true
	return json.Unmarshal(b, &n.Value)
}

// UpdateProfileRequest is PATCH /me/profile; fields left out keep their value.
type UpdateProfileRequest struct {
	FirstName *string `json:"firstName" validate:"omitempty,max=80"`
	LastName  *string `json:"lastName" validate:"omitempty,max=80"`
	// Phone and LineID: "" removes the value.
	Phone    *string `json:"phone" validate:"omitempty,max=20"`
	LineID   *string `json:"lineId" validate:"omitempty,max=60"`
	Language *string `json:"language" validate:"omitempty,oneof=th en"`
	// AvatarURL is a data URL with the new photo, or null to remove it.
	AvatarURL      Nullable[string]           `json:"avatarUrl"`
	Notifications  map[string]ChannelsRequest `json:"notifications" validate:"omitempty,dive"`
	MarketingOptIn *bool                      `json:"marketingOptIn"`
}

// ChannelsRequest is one topic of the FE NotificationMatrix; every channel is required.
type ChannelsRequest struct {
	Email *bool `json:"email" validate:"required"`
	Line  *bool `json:"line" validate:"required"`
	Web   *bool `json:"web" validate:"required"`
}

// OnboardingRequest is PATCH /me/onboarding. An empty object skips the questions.
type OnboardingRequest struct {
	Role        string              `json:"role" validate:"omitempty,oneof=seeker owner agent"`
	Preferences *PreferencesRequest `json:"preferences"`
}

// PreferencesRequest is the FE UserPreferences, also how it is stored.
type PreferencesRequest struct {
	Intent string         `json:"intent" validate:"required,oneof=buy rent both"`
	Types  []string       `json:"types" validate:"required,max=3,dive,oneof=condo house townhouse"`
	Lines  []string       `json:"lines" validate:"required,max=3,dive,oneof=bts-sukhumvit bts-silom mrt-blue"`
	Budget string         `json:"budget,omitempty" validate:"max=40"`
	Alerts *AlertsRequest `json:"alerts" validate:"required"`
}

// AlertsRequest is UserPreferences.alerts.
type AlertsRequest struct {
	Email bool `json:"email"`
	Line  bool `json:"line"`
}

// ChangePasswordRequest is POST /me/password.
type ChangePasswordRequest struct {
	CurrentPassword string `json:"currentPassword" validate:"required,max=128"`
	NewPassword     string `json:"newPassword" validate:"required,max=128"`
}

// VerifyPhoneRequest is POST /me/phone/verify.
type VerifyPhoneRequest struct {
	Code string `json:"code" validate:"required,max=20"`
}

// DataExportDTO is the 202 body of POST /me/data-export.
type DataExportDTO struct {
	JobID string `json:"jobId"`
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
