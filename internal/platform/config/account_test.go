package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_accountDefaults(t *testing.T) {
	want := Account{
		AvatarMaxBytes: 5 << 20, OTPTTL: 5 * time.Minute, OTPMaxTries: 5, OTPSendLimit: 3, OTPSendWindow: 15 * time.Minute,
		ExportLimit: 3, ExportWindow: 24 * time.Hour, ExportLinkTTL: 72 * time.Hour, DeleteGraceDays: 30, DeleteSweepCron: "0 4 * * *",
	}
	clearWorkerEnv(t)
	setRequired(t)
	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, want, cfg.Account)
	assert.Equal(t, []string{"email", "web"}, cfg.Notification.Message)
	assert.Greater(t, cfg.Account.ProfileBodyBytes(1<<20), int64(5<<20)*4/3+1<<19, "a 5 MiB photo fits as base64")

	setWorkerRequired(t)
	w, err := LoadWorker()
	require.NoError(t, err)
	assert.Equal(t, want, w.Account)
	assert.Equal(t, "data-exports", w.Storage.Buckets.Exports)
}

func TestLoad_accountInvalid(t *testing.T) {
	for key, value := range map[string]string{
		"ACCOUNT_AVATAR_MAX_BYTES":     "0",
		"ACCOUNT_OTP_TTL":              "0s",
		"ACCOUNT_OTP_SEND_LIMIT":       "0",
		"ACCOUNT_EXPORT_WINDOW":        "1ms",
		"ACCOUNT_EXPORT_LINK_TTL":      "200h",
		"ACCOUNT_DELETE_GRACE_DAYS":    "0",
		"NOTIFICATION_DEFAULT_MESSAGE": "email,fax",
	} {
		t.Run(key, func(t *testing.T) {
			clearEnv(t)
			setRequired(t)
			t.Setenv(key, value)
			_, err := Load()
			assert.ErrorContains(t, err, key)
		})
	}
}
