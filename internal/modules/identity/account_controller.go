package identity

import (
	"net/http"

	"github.com/kittiBank/proptech-api/internal/platform/auth"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
)

// The account endpoints run behind auth.RequireAuth, so there is always a principal.

// Profile handles GET /me/profile.
func (c *Controller) Profile(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.FromContext(r.Context())
	p, err := c.svc.Profile(r.Context(), u.UserID, u.Session.ID)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, r, p)
}

// UpdateProfile handles PATCH /me/profile. Its body may hold a photo, so it has its own size limit.
func (c *Controller) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	var req UpdateProfileRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	u, _ := auth.FromContext(r.Context())
	p, err := c.svc.UpdateProfile(r.Context(), u.UserID, u.Session.ID, req)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, r, p)
}

// CompleteOnboarding handles PATCH /me/onboarding.
func (c *Controller) CompleteOnboarding(w http.ResponseWriter, r *http.Request) {
	var req OnboardingRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	p, _ := auth.FromContext(r.Context())
	u, err := c.svc.CompleteOnboarding(r.Context(), p.UserID, req)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, r, ToUserDTO(u))
}

// ChangePassword handles POST /me/password: this device stays signed in.
func (c *Controller) ChangePassword(w http.ResponseWriter, r *http.Request) {
	var req ChangePasswordRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	u, _ := auth.FromContext(r.Context())
	if err := c.svc.ChangePassword(r.Context(), u.UserID, u.SessionToken, req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, r, nil)
}

// SendPhoneOTP handles POST /me/phone/otp: 202.
func (c *Controller) SendPhoneOTP(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.FromContext(r.Context())
	if err := c.svc.SendPhoneOTP(r.Context(), u.UserID); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Accepted(w, r, nil)
}

// VerifyPhone handles POST /me/phone/verify.
func (c *Controller) VerifyPhone(w http.ResponseWriter, r *http.Request) {
	var req VerifyPhoneRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	u, _ := auth.FromContext(r.Context())
	p, err := c.svc.VerifyPhone(r.Context(), u.UserID, u.Session.ID, req.Code)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, r, p)
}

// RevokeOtherSessions handles POST /me/sessions/revoke-others.
func (c *Controller) RevokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.FromContext(r.Context())
	if err := c.svc.RevokeOtherSessions(r.Context(), u.UserID, u.SessionToken); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, r, nil)
}

// RequestDataExport handles POST /me/data-export: 202 with the job id.
func (c *Controller) RequestDataExport(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.FromContext(r.Context())
	id, err := c.svc.RequestDataExport(r.Context(), u.UserID)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Accepted(w, r, DataExportDTO{JobID: id.String()})
}

// DeleteAccount handles DELETE /me: closed and signed out.
func (c *Controller) DeleteAccount(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.FromContext(r.Context())
	if err := c.svc.DeleteAccount(r.Context(), u.UserID); err != nil {
		httpx.Error(w, r, err)
		return
	}
	c.cookies.Clear(w)
	w.Header().Del(auth.CSRFHeader)
	httpx.OK(w, r, nil)
}
