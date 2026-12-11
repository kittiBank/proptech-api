// Package auth is the signed-in side of the middleware chain (CODE_RULES §8, steps 8–10):
// Session loads the user from the session cookie, CSRF guards writes, RequireAuth and RequireRole
// protect route groups. The identity module provides the PrincipalLoader.
package auth

import (
	"context"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/kittiBank/proptech-api/internal/platform/apperr"
	"github.com/kittiBank/proptech-api/internal/platform/httpx"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
	"github.com/kittiBank/proptech-api/internal/platform/session"
)

// CSRFHeader carries the session's CSRF token: the API sends it on every signed-in response and
// expects it back on every signed-in write.
const CSRFHeader = "X-CSRF-Token"

// Account roles (users.account_type), the same strings as the FE UserRole.
const (
	RoleSeeker    = "seeker"
	RoleOwner     = "owner"
	RoleAgent     = "agent"
	RoleDeveloper = "developer"
)

// SellerRoles may use the seller workspace (API_SPEC auth column `seller`).
var SellerRoles = []string{RoleOwner, RoleAgent}

// Principal is the signed-in user of a request.
type Principal struct {
	UserID uuid.UUID
	// AccountType is "" until onboarding picks a role.
	AccountType   string
	EmailVerified bool
	// SessionToken is the cookie value (sign out, "sign out other devices").
	SessionToken string
	Session      session.Session
}

// PrincipalLoader loads the user behind a session. It returns nil when the user no longer may be
// signed in (deleted, suspended, banned); the session is then ended.
type PrincipalLoader interface {
	LoadPrincipal(ctx context.Context, userID uuid.UUID) (*Principal, error)
}

// SessionStore is the part of session.Store the middleware needs.
type SessionStore interface {
	Get(ctx context.Context, token string) (*session.Session, error)
	Delete(ctx context.Context, token string) error
	Config() session.Config
}

type principalKey struct{}

// WithPrincipal returns ctx carrying p.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// FromContext returns the signed-in user, if any.
func FromContext(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(*Principal)
	return p, ok && p != nil
}

// UserID returns the signed-in user's id, if any.
func UserID(ctx context.Context) (uuid.UUID, bool) {
	p, ok := FromContext(ctx)
	if !ok {
		return uuid.Nil, false
	}
	return p.UserID, true
}

// Middleware holds what Session and CSRF need.
type Middleware struct {
	store   SessionStore
	loader  PrincipalLoader
	cookies session.Cookies
	origins map[string]bool
	// noToken are the paths that start a session (register, login): a leftover cookie there must
	// not demand its token. The origin check still applies.
	noToken map[string]bool
	log     *slog.Logger
}

// New returns the auth middleware. allowedOrigins are the CORS origins (web + admin), the only
// origins writes may come from.
func New(store SessionStore, loader PrincipalLoader, cookies session.Cookies, allowedOrigins []string, log *slog.Logger) *Middleware {
	o := make(map[string]bool, len(allowedOrigins))
	for _, s := range allowedOrigins {
		o[s] = true
	}
	return &Middleware{store: store, loader: loader, cookies: cookies, origins: o, noToken: map[string]bool{}, log: log}
}

// SkipTokenCheck lets writes to these exact paths through without the session's CSRF token. Use it
// only for endpoints that start a new session (register, login), which replace the old one.
func (m *Middleware) SkipTokenCheck(paths ...string) *Middleware {
	for _, p := range paths {
		m.noToken[p] = true
	}
	return m
}

// Session puts the signed-in user in the request ctx when the cookie names a live session, and
// sends the CSRF token in the X-CSRF-Token response header. An unknown cookie is cleared.
func (m *Middleware) Session(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := m.cookies.Read(r)
		if tok == "" {
			next.ServeHTTP(w, r)
			return
		}
		ctx := r.Context()
		sess, err := m.store.Get(ctx, tok)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		if sess == nil {
			m.cookies.Clear(w)
			next.ServeHTTP(w, r)
			return
		}
		p, err := m.loader.LoadPrincipal(ctx, sess.UserID)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		if p == nil {
			if err := m.store.Delete(ctx, tok); err != nil {
				logger.From(ctx).WarnContext(ctx, "end session of blocked user", "error", err)
			}
			m.cookies.Clear(w)
			next.ServeHTTP(w, r)
			return
		}
		p.SessionToken, p.Session = tok, *sess
		if sess.Touched && sess.Remember {
			m.cookies.Set(w, tok, m.store.Config().CookieMaxAge(*sess))
		}
		w.Header().Set(CSRFHeader, sess.CSRF)
		ctx = logger.WithLogger(ctx, logger.From(ctx).With("user_id", p.UserID.String()))
		next.ServeHTTP(w, r.WithContext(WithPrincipal(ctx, p)))
	})
}

// CSRF guards POST, PUT, PATCH and DELETE: a browser Origin (or Referer) must be one of the allowed
// origins, and a signed-in request must echo its session's CSRF token (except on SkipTokenCheck
// paths). Requests without Origin and Referer come from non-browser clients (Bruno, curl), which
// can't be tricked into sending cookies.
func (m *Middleware) CSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if !m.originAllowed(r) {
			httpx.Error(w, r, csrfError())
			return
		}
		if p, ok := FromContext(r.Context()); ok && !m.noToken[r.URL.Path] {
			got := r.Header.Get(CSRFHeader)
			if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(p.Session.CSRF)) != 1 {
				httpx.Error(w, r, csrfError())
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (m *Middleware) originAllowed(r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" {
		return m.origins[o]
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		u, err := url.Parse(ref)
		if err != nil {
			return false
		}
		return m.origins[u.Scheme+"://"+u.Host]
	}
	return true
}

func csrfError() *apperr.Error {
	return apperr.Forbidden("", "คำขอไม่ผ่านการตรวจสอบความปลอดภัย กรุณารีเฟรชหน้าแล้วลองใหม่")
}

// RequireAuth answers 401 unauthenticated unless the request is signed in.
func RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := FromContext(r.Context()); !ok {
			httpx.Error(w, r, apperr.Unauthenticated())
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireRole answers 401 when signed out and 403 forbidden unless the user's account type is one
// of roles.
func RequireRole(roles ...string) func(http.Handler) http.Handler {
	allowed := make(map[string]bool, len(roles))
	for _, r := range roles {
		allowed[r] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := FromContext(r.Context())
			if !ok {
				httpx.Error(w, r, apperr.Unauthenticated())
				return
			}
			if !allowed[p.AccountType] {
				httpx.Error(w, r, apperr.Forbidden("", ""))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
