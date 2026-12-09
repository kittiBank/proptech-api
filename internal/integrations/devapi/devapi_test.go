package devapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"

	"github.com/kittiBank/proptech-api/internal/integrations/devoutbox"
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
	Register(r, enabled, ob)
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
