package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/password"
)

func TestLoad_identityDefaults(t *testing.T) {
	clearEnv(t)
	setRequired(t)
	cfg, err := Load()
	require.NoError(t, err)

	assert.Equal(t, Session{
		CookieName: "ph_session", CookieSecure: true,
		IdleTTL: 12 * time.Hour, RememberIdleTTL: 720 * time.Hour, MaxLifetime: 2160 * time.Hour,
	}, cfg.Session)
	assert.Equal(t, password.Params{MemoryKiB: 19456, Iterations: 2, Parallelism: 1}, cfg.Password.Params())
	assert.Equal(t, Auth{
		IPLimit: 20, IPWindow: time.Minute, LoginEmailLimit: 5, LoginEmailWindow: 15 * time.Minute,
		EmailSendLimit: 3, EmailSendWindow: 15 * time.Minute,
		VerifyTokenTTL: 48 * time.Hour, ResetTokenTTL: time.Hour,
	}, cfg.Auth)
	assert.Equal(t, Legal{TermsVersion: "2026-11", PrivacyVersion: "2026-11"}, cfg.Legal)
	assert.Equal(t, "sess", cfg.Session.Store().Prefix)
}

func TestLoad_identityInvalid(t *testing.T) {
	for name, tc := range map[string]struct{ key, value, want string }{
		"insecure cookie in prod": {"APP_ENV", "production", "SESSION_COOKIE_SECURE"},
		"remember < idle":         {"SESSION_REMEMBER_IDLE_TTL", "1h", "SESSION_REMEMBER_IDLE_TTL"},
		"weak argon2":             {"PASSWORD_ARGON2_MEMORY_KIB", "8", "PASSWORD_ARGON2_MEMORY_KIB"},
		"zero ip limit":           {"AUTH_IP_LIMIT", "0", "AUTH_IP"},
		"tiny window":             {"AUTH_LOGIN_EMAIL_WINDOW", "10ms", "AUTH_LOGIN_EMAIL"},
		"cookie name":             {"SESSION_COOKIE_NAME", "bad name;", "SESSION_COOKIE_NAME"},
	} {
		t.Run(name, func(t *testing.T) {
			clearEnv(t)
			setRequired(t)
			t.Setenv("SESSION_COOKIE_SECURE", "false")
			if tc.key != "APP_ENV" {
				t.Setenv("SESSION_COOKIE_SECURE", "true")
			}
			t.Setenv(tc.key, tc.value)
			_, err := Load()
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestLoadWorker_identity(t *testing.T) {
	clearWorkerEnv(t)
	setWorkerRequired(t)
	cfg, err := LoadWorker()
	require.NoError(t, err)
	assert.Equal(t, "http://localhost:3000", cfg.WebURL)
	assert.Equal(t, 48*time.Hour, cfg.Auth.VerifyTokenTTL)

	t.Setenv("WEB_URL", "localhost:3000")
	_, err = LoadWorker()
	assert.ErrorContains(t, err, "WEB_URL")
}

func TestLoadTool_password(t *testing.T) {
	clearEnv(t)
	t.Setenv("APP_ENV", "local")
	t.Setenv("DB_URL", testDBURL)
	cfg, err := LoadTool()
	require.NoError(t, err)
	assert.Equal(t, uint32(19456), cfg.Password.MemoryKiB)
}
