package identity

import (
	"net"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/auth"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
	"github.com/kittiBank/proptech-api/internal/platform/session"
)

// Controller serves /v1/auth/* and the account endpoints under /v1/me.
type Controller struct {
	svc     *Service
	cookies session.Cookies
	cfg     session.Config
}

// NewController wires the controller. cfg gives the cookie lifetime of a remembered session.
func NewController(svc *Service, cookies session.Cookies, cfg session.Config) *Controller {
	return &Controller{svc: svc, cookies: cookies, cfg: cfg}
}

// Register handles POST /auth/register: 201 and signed in.
func (c *Controller) Register(w http.ResponseWriter, r *http.Request) {
	var req RegisterRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	res, err := c.svc.Register(r.Context(), clientOf(r), req)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	c.startSession(w, res)
	httpx.Created(w, r, ToUserDTO(res.User))
}

// Login handles POST /auth/login.
func (c *Controller) Login(w http.ResponseWriter, r *http.Request) {
	var req LoginRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	res, err := c.svc.Login(r.Context(), clientOf(r), c.cookies.Read(r), req)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	c.startSession(w, res)
	httpx.OK(w, r, ToUserDTO(res.User))
}

// OAuthLogin handles POST /auth/oauth/:provider: signed in, remembered.
func (c *Controller) OAuthLogin(w http.ResponseWriter, r *http.Request) {
	var req OAuthRequest
	if err := httpx.DecodeOptional(r, &req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	res, err := c.svc.OAuthLogin(r.Context(), clientOf(r), c.cookies.Read(r), provider(r), req.Code)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	c.startSession(w, res)
	httpx.OK(w, r, ToUserDTO(res.User))
}

// LinkAccount handles POST /me/linked/:provider.
func (c *Controller) LinkAccount(w http.ResponseWriter, r *http.Request) {
	var req OAuthRequest
	if err := httpx.DecodeOptional(r, &req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	u, _ := auth.FromContext(r.Context())
	p, err := c.svc.LinkAccount(r.Context(), u.UserID, u.Session.ID, provider(r), req.Code)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, r, p)
}

// UnlinkAccount handles DELETE /me/linked/:provider.
func (c *Controller) UnlinkAccount(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.FromContext(r.Context())
	p, err := c.svc.UnlinkAccount(r.Context(), u.UserID, u.Session.ID, provider(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, r, p)
}

func provider(r *http.Request) oauth.Provider { return oauth.Provider(chi.URLParam(r, "provider")) }

// Logout handles POST /auth/logout: ends this device's session.
func (c *Controller) Logout(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if err := c.svc.Logout(r.Context(), p.SessionToken); err != nil {
		httpx.Error(w, r, err)
		return
	}
	c.cookies.Clear(w)
	w.Header().Del(auth.CSRFHeader)
	httpx.OK(w, r, nil)
}

// Me handles GET /auth/me: the signed-in user, or data null when signed out.
func (c *Controller) Me(w http.ResponseWriter, r *http.Request) {
	id, ok := auth.UserID(r.Context())
	if !ok {
		httpx.OK(w, r, nil)
		return
	}
	u, err := c.svc.Me(r.Context(), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if u == nil {
		httpx.OK(w, r, nil)
		return
	}
	httpx.OK(w, r, ToUserDTO(u))
}

// VerifyEmail handles POST /auth/verify-email.
func (c *Controller) VerifyEmail(w http.ResponseWriter, r *http.Request) {
	var req VerifyEmailRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	u, err := c.svc.VerifyEmail(r.Context(), clientOf(r), req.Token)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, r, ToUserDTO(u))
}

// ResendVerification handles POST /auth/resend-verification: 202.
func (c *Controller) ResendVerification(w http.ResponseWriter, r *http.Request) {
	id, ok := auth.UserID(r.Context())
	if !ok {
		httpx.Error(w, r, apperr.Unauthenticated())
		return
	}
	if err := c.svc.ResendVerification(r.Context(), id); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Accepted(w, r, nil)
}

// ForgotPassword handles POST /auth/forgot-password: always 202 for a well-formed email.
func (c *Controller) ForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req ForgotPasswordRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := c.svc.ForgotPassword(r.Context(), clientOf(r), req.Email); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.Accepted(w, r, nil)
}

// ResetPassword handles POST /auth/reset-password.
func (c *Controller) ResetPassword(w http.ResponseWriter, r *http.Request) {
	var req ResetPasswordRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := c.svc.ResetPassword(r.Context(), clientOf(r), req); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.OK(w, r, nil)
}

// startSession sets the cookie (persistent only when remembered) and hands the new session's CSRF
// token to the FE. It runs after Session may have cleared a stale cookie; the later Set-Cookie wins.
func (c *Controller) startSession(w http.ResponseWriter, res *SignIn) {
	c.cookies.Set(w, res.Token, c.cfg.CookieMaxAge(res.Session))
	w.Header().Set(auth.CSRFHeader, res.Session.CSRF)
}

// clientOf is the caller's device and IP, from the connection. Behind a proxy this is the proxy (follow-up:
// trusted X-Forwarded-For).
func clientOf(r *http.Request) Client {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return Client{IP: host, Device: session.DeviceName(r.UserAgent())}
}
