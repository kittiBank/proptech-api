package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/integrations"
)

func TestLoad_platformServiceDefaults(t *testing.T) {
	clearEnv(t)
	setRequired(t)
	cfg, err := Load()
	require.NoError(t, err)

	assert.Equal(t, Redis{URL: testRedisURL}, cfg.Redis)
	assert.Equal(t, Storage{
		Endpoint: "localhost:9000", PublicURL: "http://localhost:9000",
		AccessKey: "proptech", SecretKey: "storage-secret", Region: "us-east-1",
		UploadURLTTL: 15 * time.Minute, DownloadURLTTL: 5 * time.Minute,
		Buckets: Buckets{
			ListingPhotos: "listing-photos", KYC: "kyc-documents", Invoices: "invoices",
			Exports: "data-exports", Chat: "chat-attachments",
		},
	}, cfg.Storage)
	assert.Equal(t, Encryption{Keys: testEncryptionKeys, ActiveKey: "k1"}, cfg.Encryption)
	assert.Equal(t, Dev{OutboxMax: 200, OutboxTTL: 168 * time.Hour, OAuthCodeTTL: 5 * time.Minute}, cfg.Dev, "dev endpoints are opt-in")
	for _, p := range integrations.Providers() {
		assert.Equal(t, integrations.ModeMock, cfg.Integrations.Modes()[p], p)
	}
}

func TestLoad_devEndpoints(t *testing.T) {
	clearEnv(t)
	setRequired(t)
	t.Setenv("DEV_ENDPOINTS_ENABLED", "true")
	cfg, err := Load()
	require.NoError(t, err)
	assert.True(t, cfg.Dev.EndpointsEnabled)
}

func TestLoad_platformServiceInvalid(t *testing.T) {
	for name, tc := range map[string]struct{ key, value, want string }{
		"redis scheme":       {"REDIS_URL", "http://localhost:6379", "REDIS_URL"},
		"redis missing":      {"REDIS_URL", "", "REDIS_URL"},
		"storage missing":    {"STORAGE_ENDPOINT", "", "STORAGE_ENDPOINT"},
		"bucket missing":     {"STORAGE_BUCKET_CHAT", "", "STORAGE_BUCKET_CHAT"},
		"upload ttl":         {"STORAGE_UPLOAD_URL_TTL", "0s", "STORAGE_UPLOAD_URL_TTL"},
		"download ttl long":  {"STORAGE_DOWNLOAD_URL_TTL", "200h", "STORAGE_DOWNLOAD_URL_TTL"},
		"keys missing":       {"ENCRYPTION_KEYS", "", "ENCRYPTION_KEYS"},
		"dev outbox max":     {"DEV_OUTBOX_MAX", "0", "DEV_OUTBOX_MAX"},
		"dev outbox ttl":     {"DEV_OUTBOX_TTL", "0s", "DEV_OUTBOX_TTL"},
		"dev oauth code ttl": {"DEV_OAUTH_CODE_TTL", "0s", "DEV_OAUTH_CODE_TTL"},
		"integration mode":   {"INTEGRATION_PAYMENT", "fake", "INTEGRATION_PAYMENT"},
		"integration live":   {"INTEGRATION_SMS", "live", "INTEGRATION_SMS=live"},
		"prod refuses mocks": {"APP_ENV", "production", "INTEGRATION_GOOGLE=mock"},
	} {
		t.Run(name, func(t *testing.T) {
			clearEnv(t)
			setRequired(t)
			t.Setenv(tc.key, tc.value)
			_, err := Load()
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.want)
			assert.NotContains(t, err.Error(), "storage-secret")
			assert.NotContains(t, err.Error(), testEncryptionKeys[3:])
		})
	}
}

func TestLoad_devEndpointsRefusedInProduction(t *testing.T) {
	clearEnv(t)
	setRequired(t)
	t.Setenv("APP_ENV", "production")
	t.Setenv("DEV_ENDPOINTS_ENABLED", "true")
	_, err := Load()
	assert.ErrorContains(t, err, "DEV_ENDPOINTS_ENABLED must be false in production")
}

func TestLoadWorker_smtpAndIntegrations(t *testing.T) {
	clearWorkerEnv(t)
	setWorkerRequired(t)
	cfg, err := LoadWorker()
	require.NoError(t, err)
	assert.Equal(t, SMTP{
		Host: "localhost", Port: 1025, From: "PropertyHub <no-reply@propertyhub.local>",
		TLS: "starttls", Timeout: 10 * time.Second,
	}, cfg.SMTP, "TLS on by default; .env.example turns it off for Mailpit")
	assert.Equal(t, integrations.ModeMock, cfg.Integrations.Modes()[integrations.LINEMessaging])

	t.Setenv("SMTP_HOST", "")
	_, err = LoadWorker()
	assert.ErrorContains(t, err, "SMTP_HOST")

	t.Setenv("SMTP_HOST", "localhost")
	t.Setenv("APP_ENV", "production")
	_, err = LoadWorker()
	assert.ErrorContains(t, err, "INTEGRATION_LINE_MESSAGING=mock")
}
