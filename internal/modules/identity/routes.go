package identity

import (
	"github.com/go-chi/chi/v5"

	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/platform/auth"
)

// Paths of the endpoints that start a session.
const (
	RegisterPath = "/v1/auth/register"
	LoginPath    = "/v1/auth/login"
	oauthPath    = "/v1/auth/oauth/"
	// ProfilePath takes a photo inside its JSON body, so cmd/api gives its PATCH a higher body limit.
	ProfilePath = "/v1/me/profile"
)

// SessionStartPaths go to auth.Middleware.SkipTokenCheck: a leftover session cookie must not block
// signing in again (the new session replaces it).
var SessionStartPaths = []string{
	RegisterPath, LoginPath, oauthPath + string(oauth.Google), oauthPath + string(oauth.LINE),
}

// Routes adds /v1/auth/* and the account endpoints under /v1/me. The router already runs auth.Middleware Session and CSRF for every route.
// Full paths (no sub-router) so the contract's 501 handler can still fill the other /v1/auth routes.
func Routes(r chi.Router, c *Controller) {
	r.Post(RegisterPath, c.Register)
	r.Post(LoginPath, c.Login)
	r.Post(oauthPath+"{provider}", c.OAuthLogin)
	r.Get("/v1/auth/me", c.Me)
	r.Post("/v1/auth/verify-email", c.VerifyEmail)
	r.Post("/v1/auth/forgot-password", c.ForgotPassword)
	r.Post("/v1/auth/reset-password", c.ResetPassword)
	signedIn := r.With(auth.RequireAuth)
	signedIn.Post("/v1/auth/logout", c.Logout)
	signedIn.Post("/v1/auth/resend-verification", c.ResendVerification)
	signedIn.Get(ProfilePath, c.Profile)
	signedIn.Patch(ProfilePath, c.UpdateProfile)
	signedIn.Patch("/v1/me/onboarding", c.CompleteOnboarding)
	signedIn.Post("/v1/me/password", c.ChangePassword)
	signedIn.Post("/v1/me/phone/otp", c.SendPhoneOTP)
	signedIn.Post("/v1/me/phone/verify", c.VerifyPhone)
	signedIn.Post("/v1/me/sessions/revoke-others", c.RevokeOtherSessions)
	signedIn.Post("/v1/me/data-export", c.RequestDataExport)
	signedIn.Delete("/v1/me", c.DeleteAccount)
	signedIn.Post("/v1/me/linked/{provider}", c.LinkAccount)
	signedIn.Delete("/v1/me/linked/{provider}", c.UnlinkAccount)
}
