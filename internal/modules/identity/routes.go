package identity

import (
	"github.com/go-chi/chi/v5"

	"github.com/kittiBank/proptech-api/internal/platform/auth"
)

// Routes adds /v1/auth/*. The router already runs auth.Middleware Session and CSRF for every route.
// Full paths (no sub-router) so the contract's 501 handler can still fill the other /v1/auth routes.
func Routes(r chi.Router, c *Controller) {
	r.Post("/v1/auth/register", c.Register)
	r.Post("/v1/auth/login", c.Login)
	r.Get("/v1/auth/me", c.Me)
	r.Post("/v1/auth/verify-email", c.VerifyEmail)
	r.Post("/v1/auth/forgot-password", c.ForgotPassword)
	r.Post("/v1/auth/reset-password", c.ResetPassword)
	signedIn := r.With(auth.RequireAuth)
	signedIn.Post("/v1/auth/logout", c.Logout)
	signedIn.Post("/v1/auth/resend-verification", c.ResendVerification)
}
