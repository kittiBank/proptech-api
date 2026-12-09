package session

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfig_Validate(t *testing.T) {
	ok := Config{Prefix: "sess", IdleTTL: 12 * time.Hour, RememberIdleTTL: 720 * time.Hour, MaxLifetime: 2160 * time.Hour}
	require.NoError(t, ok.Validate())
	for name, mutate := range map[string]func(*Config){
		"no prefix":       func(c *Config) { c.Prefix = "" },
		"idle zero":       func(c *Config) { c.IdleTTL = 0 },
		"remember < idle": func(c *Config) { c.RememberIdleTTL = time.Hour },
		"max < remember":  func(c *Config) { c.MaxLifetime = time.Hour },
		"remember zero":   func(c *Config) { c.RememberIdleTTL = 0 },
	} {
		c := ok
		mutate(&c)
		assert.Error(t, c.Validate(), name)
	}
}

func TestCookies_setRememberedIsPersistent(t *testing.T) {
	c := Cookies{Name: "ph_session", Secure: true, Domain: "propertyhub.test"}
	rec := httptest.NewRecorder()
	c.Set(rec, "tok", 720*time.Hour)
	ck := rec.Result().Cookies()[0]
	assert.Equal(t, "ph_session", ck.Name)
	assert.Equal(t, "tok", ck.Value)
	assert.Equal(t, int((720 * time.Hour).Seconds()), ck.MaxAge)
	assert.True(t, ck.HttpOnly)
	assert.True(t, ck.Secure)
	assert.Equal(t, http.SameSiteLaxMode, ck.SameSite)
	assert.Equal(t, "/", ck.Path)
	assert.Equal(t, "propertyhub.test", ck.Domain)
}

func TestCookies_setNotRememberedIsBrowserSession(t *testing.T) {
	rec := httptest.NewRecorder()
	Cookies{Name: "ph_session"}.Set(rec, "tok", 0)
	ck := rec.Result().Cookies()[0]
	assert.Equal(t, 0, ck.MaxAge, "no Max-Age: gone when the browser closes")
	assert.True(t, ck.HttpOnly)
}

func TestCookies_clearAndRead(t *testing.T) {
	c := Cookies{Name: "ph_session"}
	rec := httptest.NewRecorder()
	c.Clear(rec)
	assert.Equal(t, -1, rec.Result().Cookies()[0].MaxAge)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	assert.Empty(t, c.Read(req))
	req.AddCookie(&http.Cookie{Name: "ph_session", Value: "abc"})
	assert.Equal(t, "abc", c.Read(req))
}

func TestSession_CookieMaxAge(t *testing.T) {
	cfg := Config{Prefix: "s", IdleTTL: time.Hour, RememberIdleTTL: 10 * time.Hour, MaxLifetime: 20 * time.Hour}
	assert.Equal(t, time.Duration(0), cfg.CookieMaxAge(Session{Remember: false}))
	assert.Equal(t, 10*time.Hour, cfg.CookieMaxAge(Session{Remember: true}))
}
