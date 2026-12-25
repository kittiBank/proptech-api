package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/integrations"
)

// clearEnv sets every variable the loader reads to empty so the host env never leaks into a test.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"APP_ENV", "HTTP_ADDR", "HTTP_READ_HEADER_TIMEOUT", "HTTP_READ_TIMEOUT",
		"HTTP_WRITE_TIMEOUT", "HTTP_IDLE_TIMEOUT", "SHUTDOWN_TIMEOUT", "READINESS_TIMEOUT",
		"LOG_LEVEL", "LOG_FORMAT", "HTTP_MAX_BODY_BYTES", "CORS_ALLOWED_ORIGINS", "CORS_MAX_AGE", "DOCS_ENABLED",
		"DB_URL", "DB_MAX_OPEN_CONNS", "DB_MAX_IDLE_CONNS", "DB_CONN_MAX_LIFETIME", "DB_CONN_MAX_IDLE_TIME",
		"DB_SLOW_QUERY", "REDIS_URL", "DEV_ENDPOINTS_ENABLED", "DEV_OUTBOX_MAX", "DEV_OUTBOX_TTL", "DEV_OAUTH_CODE_TTL",
		"STORAGE_ENDPOINT", "STORAGE_USE_SSL", "STORAGE_PUBLIC_URL", "STORAGE_ACCESS_KEY", "STORAGE_SECRET_KEY",
		"STORAGE_REGION", "STORAGE_UPLOAD_URL_TTL", "STORAGE_DOWNLOAD_URL_TTL", "STORAGE_BUCKET_LISTING_PHOTOS",
		"STORAGE_BUCKET_KYC", "STORAGE_BUCKET_INVOICES", "STORAGE_BUCKET_EXPORTS", "STORAGE_BUCKET_CHAT",
		"ENCRYPTION_KEYS", "ENCRYPTION_ACTIVE_KEY",
		"SESSION_COOKIE_NAME", "SESSION_COOKIE_DOMAIN", "SESSION_COOKIE_SECURE", "SESSION_IDLE_TTL",
		"SESSION_REMEMBER_IDLE_TTL", "SESSION_MAX_LIFETIME", "PASSWORD_ARGON2_MEMORY_KIB", "PASSWORD_ARGON2_ITERATIONS",
		"PASSWORD_ARGON2_PARALLELISM", "AUTH_IP_LIMIT", "AUTH_IP_WINDOW", "AUTH_LOGIN_EMAIL_LIMIT", "AUTH_LOGIN_EMAIL_WINDOW",
		"AUTH_EMAIL_SEND_LIMIT", "AUTH_EMAIL_SEND_WINDOW", "AUTH_VERIFY_TOKEN_TTL", "AUTH_RESET_TOKEN_TTL",
		"LEGAL_TERMS_VERSION", "LEGAL_PRIVACY_VERSION", "WEB_URL",
		"CATALOG_NEARBY_RADIUS_M", "CATALOG_WALK_FACTOR", "CATALOG_STATION_PAGE_M", "CATALOG_STATION_SEARCH_M", "CATALOG_STATION_MAX",
		"CATALOG_PLACES_RADIUS_M", "CATALOG_PLACES_MAX", "CATALOG_ENQUIRY_LIMIT", "CATALOG_ENQUIRY_WINDOW",
		"CATALOG_DEFAULT_RESPONSE_MINUTES", "CATALOG_DEFAULT_LANGUAGES",
		"ACCOUNT_AVATAR_MAX_BYTES", "ACCOUNT_OTP_TTL", "ACCOUNT_OTP_MAX_TRIES", "ACCOUNT_OTP_SEND_LIMIT", "ACCOUNT_OTP_SEND_WINDOW",
		"ACCOUNT_EXPORT_LIMIT", "ACCOUNT_EXPORT_WINDOW", "ACCOUNT_EXPORT_LINK_TTL", "ACCOUNT_DELETE_GRACE_DAYS", "ACCOUNT_DELETE_SWEEP_CRON",
		"NOTIFICATION_DEFAULT_SAVED_SEARCH", "NOTIFICATION_DEFAULT_PRICE_DROP", "NOTIFICATION_DEFAULT_MESSAGE",
		"NOTIFICATION_DEFAULT_LISTING_CLOSED", "NOTIFICATION_DEFAULT_NEW_PROJECT",
		"SMTP_HOST", "SMTP_PORT", "SMTP_USERNAME", "SMTP_PASSWORD", "SMTP_FROM", "SMTP_TLS", "SMTP_TIMEOUT",
	} {
		t.Setenv(k, "")
	}
	for _, p := range integrations.Providers() {
		t.Setenv(p.EnvName(), "")
	}
}

// setRequired sets the variables that have no default.
func setRequired(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "local")
	t.Setenv("CORS_ALLOWED_ORIGINS", "http://localhost:3000,http://admin.localhost:3000")
	t.Setenv("DB_URL", testDBURL)
	t.Setenv("REDIS_URL", testRedisURL)
	setStorageRequired(t)
	t.Setenv("ENCRYPTION_KEYS", testEncryptionKeys)
	t.Setenv("ENCRYPTION_ACTIVE_KEY", "k1")
}

func setStorageRequired(t *testing.T) {
	t.Helper()
	t.Setenv("STORAGE_ENDPOINT", "localhost:9000")
	t.Setenv("STORAGE_PUBLIC_URL", "http://localhost:9000")
	t.Setenv("STORAGE_ACCESS_KEY", "proptech")
	t.Setenv("STORAGE_SECRET_KEY", "storage-secret")
	t.Setenv("STORAGE_BUCKET_LISTING_PHOTOS", "listing-photos")
	t.Setenv("STORAGE_BUCKET_KYC", "kyc-documents")
	t.Setenv("STORAGE_BUCKET_INVOICES", "invoices")
	t.Setenv("STORAGE_BUCKET_EXPORTS", "data-exports")
	t.Setenv("STORAGE_BUCKET_CHAT", "chat-attachments")
}

// testEncryptionKeys is one 32-byte key of zeros, for tests only.
const testEncryptionKeys = "k1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

const testDBURL = "postgres://u:p@localhost:5432/db?sslmode=disable"

func TestLoad_defaults(t *testing.T) {
	clearEnv(t)
	setRequired(t)

	cfg, err := Load()
	require.NoError(t, err)

	assert.Equal(t, EnvLocal, cfg.AppEnv)
	assert.Equal(t, ":8080", cfg.HTTP.Addr)
	assert.Equal(t, 5*time.Second, cfg.HTTP.ReadHeaderTimeout)
	assert.Equal(t, 15*time.Second, cfg.HTTP.ReadTimeout)
	assert.Equal(t, 30*time.Second, cfg.HTTP.WriteTimeout)
	assert.Equal(t, 60*time.Second, cfg.HTTP.IdleTimeout)
	assert.Equal(t, 15*time.Second, cfg.HTTP.ShutdownTimeout)
	assert.Equal(t, 2*time.Second, cfg.ReadinessTimeout)
	assert.Equal(t, "info", cfg.Log.Level)
	assert.Equal(t, "json", cfg.Log.Format)
	assert.Equal(t, int64(1<<20), cfg.HTTP.MaxBodyBytes)
	assert.Equal(t, []string{"http://localhost:3000", "http://admin.localhost:3000"}, cfg.CORS.AllowedOrigins)
	assert.Equal(t, 10*time.Minute, cfg.CORS.MaxAge)
	assert.False(t, cfg.DocsEnabled, "docs are opt-in")
	assert.Equal(t, DB{
		URL:             testDBURL,
		MaxOpenConns:    20,
		MaxIdleConns:    10,
		ConnMaxLifetime: 30 * time.Minute,
		ConnMaxIdleTime: 5 * time.Minute,
		SlowQuery:       200 * time.Millisecond,
	}, cfg.DB)
}

func TestLoad_docs(t *testing.T) {
	for _, env := range []string{"local", "staging"} {
		clearEnv(t)
		setRequired(t)
		t.Setenv("APP_ENV", env)
		t.Setenv("DOCS_ENABLED", "true")
		cfg, err := Load()
		require.NoError(t, err, env)
		assert.True(t, cfg.DocsEnabled, env)
	}

	clearEnv(t)
	setRequired(t)
	t.Setenv("APP_ENV", "production")
	t.Setenv("DOCS_ENABLED", "true")
	_, err := Load()
	assert.ErrorContains(t, err, "DOCS_ENABLED", "production never serves /docs")
}

func TestLoad_overrides(t *testing.T) {
	clearEnv(t)
	setRequired(t)
	t.Setenv("APP_ENV", "staging")
	t.Setenv("HTTP_ADDR", ":9090")
	t.Setenv("SHUTDOWN_TIMEOUT", "3s")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("LOG_FORMAT", "text")

	cfg, err := Load()
	require.NoError(t, err)

	assert.Equal(t, EnvStaging, cfg.AppEnv)
	assert.Equal(t, ":9090", cfg.HTTP.Addr)
	assert.Equal(t, 3*time.Second, cfg.HTTP.ShutdownTimeout)
	assert.Equal(t, "debug", cfg.Log.Level)
	assert.Equal(t, "text", cfg.Log.Format)
}

func TestLoad_invalid(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{"missing APP_ENV", map[string]string{"APP_ENV": ""}},
		{"unknown APP_ENV", map[string]string{"APP_ENV": "dev"}},
		{"unknown LOG_LEVEL", map[string]string{"LOG_LEVEL": "verbose"}},
		{"unknown LOG_FORMAT", map[string]string{"LOG_FORMAT": "xml"}},
		{"bad duration", map[string]string{"SHUTDOWN_TIMEOUT": "soon"}},
		{"non-positive timeout", map[string]string{"READINESS_TIMEOUT": "0s"}},
		{"empty HTTP_ADDR", map[string]string{"HTTP_ADDR": " "}},
		{"missing CORS_ALLOWED_ORIGINS", map[string]string{"CORS_ALLOWED_ORIGINS": ""}},
		{"non-positive body limit", map[string]string{"HTTP_MAX_BODY_BYTES": "0"}},
		{"non-positive CORS_MAX_AGE", map[string]string{"CORS_MAX_AGE": "0s"}},
		{"missing DB_URL", map[string]string{"DB_URL": ""}},
		{"DB_URL not postgres", map[string]string{"DB_URL": "mysql://u:p@localhost/db"}},
		{"non-positive DB_MAX_OPEN_CONNS", map[string]string{"DB_MAX_OPEN_CONNS": "0"}},
		{"negative DB_MAX_IDLE_CONNS", map[string]string{"DB_MAX_IDLE_CONNS": "-1"}},
		{"idle above open", map[string]string{"DB_MAX_OPEN_CONNS": "5", "DB_MAX_IDLE_CONNS": "6"}},
		{"non-positive DB_CONN_MAX_LIFETIME", map[string]string{"DB_CONN_MAX_LIFETIME": "0s"}},
		{"non-positive DB_SLOW_QUERY", map[string]string{"DB_SLOW_QUERY": "0s"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			setRequired(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			_, err := Load()
			assert.Error(t, err)
		})
	}
}

func TestLoad_dbURLAcceptsPostgresqlScheme(t *testing.T) {
	clearEnv(t)
	setRequired(t)
	t.Setenv("DB_URL", "postgresql://u:p@db:5432/x")
	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "postgresql://u:p@db:5432/x", cfg.DB.URL)
}

// LoadTool serves cmd/migrate and cmd/seed: it needs only APP_ENV, LOG_* and DB_*, not the HTTP settings.
func TestLoadTool(t *testing.T) {
	clearEnv(t)
	t.Setenv("APP_ENV", "local")
	t.Setenv("DB_URL", testDBURL)

	cfg, err := LoadTool()
	require.NoError(t, err)
	assert.Equal(t, EnvLocal, cfg.AppEnv)
	assert.Equal(t, "info", cfg.Log.Level)
	assert.Equal(t, testDBURL, cfg.DB.URL)
	assert.Equal(t, 20, cfg.DB.MaxOpenConns)
}

func TestLoadTool_invalid(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"missing APP_ENV": {"APP_ENV": ""},
		"missing DB_URL":  {"DB_URL": ""},
		"bad LOG_LEVEL":   {"LOG_LEVEL": "loud"},
		"bad pool":        {"DB_MAX_OPEN_CONNS": "0"},
	} {
		t.Run(name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv("APP_ENV", "local")
			t.Setenv("DB_URL", testDBURL)
			for k, v := range env {
				t.Setenv(k, v)
			}
			_, err := LoadTool()
			assert.Error(t, err)
		})
	}
}

func TestEnv_Valid(t *testing.T) {
	assert.True(t, EnvLocal.Valid())
	assert.True(t, EnvStaging.Valid())
	assert.True(t, EnvProduction.Valid())
	assert.False(t, Env("dev").Valid())
}
