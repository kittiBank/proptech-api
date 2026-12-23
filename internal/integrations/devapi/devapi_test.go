package devapi

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"

	"github.com/kittiBank/proptech-api/internal/integrations/devoutbox"
	"github.com/kittiBank/proptech-api/internal/integrations/oauth"
	"github.com/kittiBank/proptech-api/internal/platform/middleware"
)

type fakeOutbox struct {
	entries []devoutbox.Entry
	err     error
}

func (f fakeOutbox) List(context.Context) ([]devoutbox.Entry, error) { return f.entries, f.err }

func router(enabled bool, ob Outbox) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.MockTracking)
	Register(r, enabled, Deps{Outbox: ob, OAuth: map[oauth.Provider]OAuthMock{oauth.Google: fakeOAuth{}},
		RedirectOrigins: []string{"http://localhost:3000"}})
	return r
}

func serve(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Request-Id", "req_test")
	h.ServeHTTP(rec, req)
	return rec
}

func TestOutbox_listsEntriesAsMock(t *testing.T) {
	ob := fakeOutbox{entries: []devoutbox.Entry{{
		Channel: devoutbox.SMS, To: "0812345678", Body: "รหัส OTP 123456",
		SentAt: time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC),
	}}}
	rec := serve(router(true, ob), http.MethodGet, "/v1/dev/outbox")

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "true", rec.Header().Get("X-Mock"))
	assert.JSONEq(t, `{"success":true,"error":null,
		"data":[{"channel":"sms","to":"0812345678","body":"รหัส OTP 123456","sentAt":"2026-12-09T03:00:00Z"}],
		"meta":{"requestId":"req_test","mock":true}}`, rec.Body.String())
}

func TestOutbox_emptyIsArray(t *testing.T) {
	rec := serve(router(true, fakeOutbox{}), http.MethodGet, "/v1/dev/outbox")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"data":[]`)
}

func TestOutbox_storeErrorIs500(t *testing.T) {
	rec := serve(router(true, fakeOutbox{err: errors.New("redis down")}), http.MethodGet, "/v1/dev/outbox")
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.NotContains(t, rec.Body.String(), "redis down")
}

func TestDisabled_everyDevRouteIs404(t *testing.T) {
	h := router(false, fakeOutbox{})
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/v1/dev/outbox"},
		{http.MethodGet, "/v1/dev/oauth/google"},
		{http.MethodPost, "/v1/dev/payments/01JABC/complete"},
	} {
		rec := serve(h, tc.method, tc.path)
		assert.Equal(t, http.StatusNotFound, rec.Code, tc.path)
		assert.Contains(t, rec.Body.String(), `"not_found"`, tc.path)
	}
}

type fakeOAuth struct{}

func (fakeOAuth) Accounts() []oauth.Profile {
	return []oauth.Profile{{UserID: "g-1", Email: "a@example.com", FirstName: "<b>A</b>"}, {UserID: "g-2"}}
}

func (fakeOAuth) IssueCode(_ context.Context, sub string) (string, error) { return "code-" + sub, nil }

func TestOAuthConsent_redirectsBackWithCodeAndState(t *testing.T) {
	rec := serve(router(true, fakeOutbox{}), http.MethodGet,
		"/v1/dev/oauth/google?state=s%261&redirect_uri=http%3A%2F%2Flocalhost%3A3000%2Fcb%3Fnext%3D%252F")
	body := html.UnescapeString(rec.Body.String())
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "text/html")
	assert.Equal(t, "true", rec.Header().Get("X-Mock"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Contains(t, body, "http://localhost:3000/cb?code=code-g-1&next=%2F&state=s%261")
	assert.Contains(t, body, "code=code-g-2")
	assert.Contains(t, body, "error=access_denied")
	assert.NotContains(t, rec.Body.String(), "<b>A</b>", "escaped")
}

func TestOAuthConsent_withoutRedirectShowsCodes(t *testing.T) {
	rec := serve(router(true, fakeOutbox{}), http.MethodGet, "/v1/dev/oauth/google")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "code-g-1")
	assert.NotContains(t, rec.Body.String(), "href=")
}

func TestOAuthConsent_refused(t *testing.T) {
	h := router(true, fakeOutbox{})
	for _, uri := range []string{"http://evil.test/cb", "http://localhost:3000@evil.test/", "javascript:alert(1)", "/cb",
		"http://u@localhost:3000/cb"} {
		rec := serve(h, http.MethodGet, "/v1/dev/oauth/google?redirect_uri="+url.QueryEscape(uri))
		assert.Equal(t, http.StatusBadRequest, rec.Code, uri)
	}
	assert.Equal(t, http.StatusNotFound, serve(h, http.MethodGet, "/v1/dev/oauth/facebook").Code)
}
