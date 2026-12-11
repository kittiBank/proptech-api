package auth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/session"
)

var (
	userID  = ids.New()
	cookies = session.Cookies{Name: "ph_session"}
	sessCfg = session.Config{Prefix: "s", IdleTTL: time.Hour, RememberIdleTTL: 10 * time.Hour, MaxLifetime: 20 * time.Hour}
)

type fakeStore struct {
	sessions map[string]*session.Session
	deleted  []string
	err      error
}

func (f *fakeStore) Get(_ context.Context, tok string) (*session.Session, error) {
	if f.err != nil {
		return nil, f.err
	}
	s := f.sessions[tok]
	if s == nil {
		return nil, nil
	}
	cp := *s
	return &cp, nil
}

func (f *fakeStore) Delete(_ context.Context, tok string) error {
	f.deleted = append(f.deleted, tok)
	delete(f.sessions, tok)
	return nil
}

func (f *fakeStore) Config() session.Config { return sessCfg }

type fakeLoader map[uuid.UUID]*Principal

func (f fakeLoader) LoadPrincipal(_ context.Context, id uuid.UUID) (*Principal, error) {
	p := f[id]
	if p == nil {
		return nil, nil
	}
	cp := *p
	return &cp, nil
}

func newMW(store *fakeStore, loader fakeLoader) *Middleware {
	return New(store, loader, cookies, []string{"http://localhost:3000"}, slog.New(slog.DiscardHandler))
}

func signedIn(remember bool) (*fakeStore, fakeLoader) {
	return &fakeStore{sessions: map[string]*session.Session{
		"tok": {ID: "h", UserID: userID, CSRF: "csrf-1", Remember: remember, Touched: true},
	}}, fakeLoader{
		userID: {UserID: userID, AccountType: RoleOwner},
	}
}

// chain runs Session → CSRF → h, like the router.
func chain(m *Middleware, h http.Handler) http.Handler { return m.Session(m.CSRF(h)) }

func echo() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := FromContext(r.Context()); ok {
			_, _ = io.WriteString(w, "user:"+p.UserID.String())
			return
		}
		_, _ = io.WriteString(w, "anon")
	})
}

func req(method, origin, csrf string, withCookie bool) *http.Request {
	r := httptest.NewRequest(method, "/v1/x", strings.NewReader("{}"))
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if csrf != "" {
		r.Header.Set(CSRFHeader, csrf)
	}
	if withCookie {
		r.AddCookie(&http.Cookie{Name: "ph_session", Value: "tok"})
	}
	return r
}

func TestSession_loadsPrincipalAndSendsCSRFToken(t *testing.T) {
	store, loader := signedIn(false)
	rec := httptest.NewRecorder()
	chain(newMW(store, loader), echo()).ServeHTTP(rec, req(http.MethodGet, "", "", true))

	assert.Equal(t, "user:"+userID.String(), rec.Body.String())
	assert.Equal(t, "csrf-1", rec.Header().Get(CSRFHeader))
	assert.Empty(t, rec.Result().Cookies(), "browser-session cookie isn't rewritten")
}

func TestSession_rememberedCookieSlides(t *testing.T) {
	store, loader := signedIn(true)
	rec := httptest.NewRecorder()
	chain(newMW(store, loader), echo()).ServeHTTP(rec, req(http.MethodGet, "", "", true))
	ck := rec.Result().Cookies()
	require.Len(t, ck, 1)
	assert.Equal(t, int((10 * time.Hour).Seconds()), ck[0].MaxAge)
}

func TestSession_unknownTokenClearsCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	chain(newMW(&fakeStore{}, fakeLoader{}), echo()).ServeHTTP(rec, req(http.MethodGet, "", "", true))
	assert.Equal(t, "anon", rec.Body.String())
	require.Len(t, rec.Result().Cookies(), 1)
	assert.Equal(t, -1, rec.Result().Cookies()[0].MaxAge)
	assert.Empty(t, rec.Header().Get(CSRFHeader))
}

func TestSession_blockedOrDeletedUserIsSignedOut(t *testing.T) {
	store, _ := signedIn(false)
	rec := httptest.NewRecorder()
	chain(newMW(store, fakeLoader{}), echo()).ServeHTTP(rec, req(http.MethodGet, "", "", true))
	assert.Equal(t, "anon", rec.Body.String())
	assert.Equal(t, []string{"tok"}, store.deleted, "session of a suspended/deleted user is removed")
}

func TestSession_storeErrorIs500(t *testing.T) {
	rec := httptest.NewRecorder()
	chain(newMW(&fakeStore{err: errors.New("redis down")}, fakeLoader{}), echo()).
		ServeHTTP(rec, req(http.MethodGet, "", "", true))
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.NotContains(t, rec.Body.String(), "redis")
}

func TestCSRF(t *testing.T) {
	for name, tc := range map[string]struct {
		method, origin, csrf string
		cookie               bool
		want                 int
	}{
		"GET needs nothing":                 {http.MethodGet, "http://evil.test", "", true, 200},
		"anon POST, allowed origin":         {http.MethodPost, "http://localhost:3000", "", false, 200},
		"anon POST, no origin (Bruno/curl)": {http.MethodPost, "", "", false, 200},
		"anon POST, other origin":           {http.MethodPost, "http://evil.test", "", false, 403},
		"signed-in POST with token":         {http.MethodPost, "http://localhost:3000", "csrf-1", true, 200},
		"signed-in POST without token":      {http.MethodPost, "http://localhost:3000", "", true, 403},
		"signed-in POST wrong token":        {http.MethodPost, "http://localhost:3000", "nope", true, 403},
		"signed-in DELETE with token":       {http.MethodDelete, "", "csrf-1", true, 200},
		"signed-in token but other origin":  {http.MethodPatch, "http://evil.test", "csrf-1", true, 403},
	} {
		t.Run(name, func(t *testing.T) {
			store, loader := signedIn(false)
			rec := httptest.NewRecorder()
			chain(newMW(store, loader), echo()).ServeHTTP(rec, req(tc.method, tc.origin, tc.csrf, tc.cookie))
			assert.Equal(t, tc.want, rec.Code, rec.Body.String())
			if tc.want == 403 {
				assert.Contains(t, rec.Body.String(), `"forbidden"`)
			}
		})
	}
}

// Register and login start a session, so a leftover cookie must not lock the user out of them:
// they skip the token check but keep the origin check (login CSRF).
func TestCSRF_sessionStartPathsSkipTokenCheck(t *testing.T) {
	for name, tc := range map[string]struct {
		path, origin string
		want         int
	}{
		"login, leftover session, no token":    {"/v1/auth/login", "http://localhost:3000", 200},
		"register, leftover session, no token": {"/v1/auth/register", "", 200},
		"login from another site":              {"/v1/auth/login", "http://evil.test", 403},
		"other write still needs the token":    {"/v1/auth/logout", "http://localhost:3000", 403},
		"prefix match is not enough":           {"/v1/auth/login/x", "http://localhost:3000", 403},
	} {
		t.Run(name, func(t *testing.T) {
			store, loader := signedIn(false)
			m := newMW(store, loader).SkipTokenCheck("/v1/auth/login", "/v1/auth/register")
			r := req(http.MethodPost, tc.origin, "", true)
			r.URL.Path = tc.path
			rec := httptest.NewRecorder()
			chain(m, echo()).ServeHTTP(rec, r)
			assert.Equal(t, tc.want, rec.Code, rec.Body.String())
		})
	}
}

func TestCSRF_refererWhenNoOrigin(t *testing.T) {
	store, loader := signedIn(false)
	h := chain(newMW(store, loader), echo())

	r := req(http.MethodPost, "", "", false)
	r.Header.Set("Referer", "http://evil.test/page")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	r = req(http.MethodPost, "", "", false)
	r.Header.Set("Referer", "http://localhost:3000/login?next=/")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestRequireAuth(t *testing.T) {
	store, loader := signedIn(false)
	m := newMW(store, loader)
	h := m.Session(RequireAuth(echo()))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req(http.MethodGet, "", "", false))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Contains(t, rec.Body.String(), `"unauthenticated"`)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req(http.MethodGet, "", "", true))
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestRequireRole(t *testing.T) {
	store, loader := signedIn(false)
	m := newMW(store, loader)

	rec := httptest.NewRecorder()
	m.Session(RequireRole(SellerRoles...)(echo())).ServeHTTP(rec, req(http.MethodGet, "", "", true))
	assert.Equal(t, http.StatusOK, rec.Code, "owner is a seller")

	rec = httptest.NewRecorder()
	m.Session(RequireRole(RoleAgent)(echo())).ServeHTTP(rec, req(http.MethodGet, "", "", true))
	assert.Equal(t, http.StatusForbidden, rec.Code)

	rec = httptest.NewRecorder()
	m.Session(RequireRole(RoleAgent)(echo())).ServeHTTP(rec, req(http.MethodGet, "", "", false))
	assert.Equal(t, http.StatusUnauthorized, rec.Code, "signed out is 401, not 403")
}

func TestHelpers(t *testing.T) {
	ctx := WithPrincipal(context.Background(), &Principal{UserID: userID, SessionToken: "tok"})
	id, ok := UserID(ctx)
	assert.True(t, ok)
	assert.Equal(t, userID, id)
	_, ok = UserID(context.Background())
	assert.False(t, ok)
}
