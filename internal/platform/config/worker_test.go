package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testRabbitURL = "amqp://u:p@localhost:5672/"
	testRedisURL  = "redis://:p@localhost:6379/0"
)

// clearWorkerEnv empties every variable LoadWorker reads, so the host env never leaks in.
func clearWorkerEnv(t *testing.T) {
	t.Helper()
	clearEnv(t)
	for _, k := range []string{
		"WORKER_HTTP_ADDR", "RABBITMQ_URL", "RABBITMQ_PREFETCH", "RABBITMQ_HANDLER_TIMEOUT", "RABBITMQ_RETRY_DELAYS",
		"REDIS_URL", "OUTBOX_RELAY_INTERVAL", "OUTBOX_BATCH_SIZE", "OUTBOX_RETENTION_DAYS", "OUTBOX_CLEANUP_CRON",
		"PROCESSED_MESSAGES_RETENTION_DAYS", "PROCESSED_MESSAGES_CLEANUP_CRON", "SCHEDULER_TIMEZONE", "SCHEDULER_LOCK_TTL",
	} {
		t.Setenv(k, "")
	}
}

func setWorkerRequired(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "local")
	t.Setenv("DB_URL", testDBURL)
	t.Setenv("RABBITMQ_URL", testRabbitURL)
	t.Setenv("REDIS_URL", testRedisURL)
	t.Setenv("SMTP_HOST", "localhost")
	t.Setenv("SMTP_PORT", "1025")
	t.Setenv("SMTP_FROM", "PropertyHub <no-reply@propertyhub.local>")
	t.Setenv("WEB_URL", "http://localhost:3000")
	setStorageRequired(t)
}

func TestLoadWorker_defaults(t *testing.T) {
	clearWorkerEnv(t)
	setWorkerRequired(t)

	cfg, err := LoadWorker()
	require.NoError(t, err)

	assert.Equal(t, ":8081", cfg.HTTPAddr)
	assert.Equal(t, 15*time.Second, cfg.ShutdownTimeout)
	assert.Equal(t, 2*time.Second, cfg.ReadinessTimeout)
	assert.Equal(t, testDBURL, cfg.DB.URL)
	assert.Equal(t, RabbitMQ{
		URL:            testRabbitURL,
		Prefetch:       10,
		HandlerTimeout: 30 * time.Second,
		RetryDelays:    []time.Duration{5 * time.Second, time.Minute, 10 * time.Minute},
	}, cfg.RabbitMQ)
	assert.Equal(t, testRedisURL, cfg.Redis.URL)
	assert.Equal(t, Outbox{
		RelayInterval: time.Second,
		BatchSize:     100,
		RetentionDays: 7,
		CleanupCron:   "0 3 * * *",
	}, cfg.Outbox)
	assert.Equal(t, ProcessedMessages{RetentionDays: 30, CleanupCron: "30 3 * * *"}, cfg.ProcessedMessages)
	assert.Equal(t, "Asia/Bangkok", cfg.Scheduler.Timezone)
	assert.Equal(t, 30*time.Second, cfg.Scheduler.LockTTL)
	assert.Equal(t, "Asia/Bangkok", cfg.Scheduler.Location.String())
}

func TestLoadWorker_overrides(t *testing.T) {
	clearWorkerEnv(t)
	setWorkerRequired(t)
	t.Setenv("RABBITMQ_RETRY_DELAYS", "1s,2s")
	t.Setenv("RABBITMQ_PREFETCH", "4")
	t.Setenv("SCHEDULER_TIMEZONE", "UTC")

	cfg, err := LoadWorker()
	require.NoError(t, err)
	assert.Equal(t, []time.Duration{time.Second, 2 * time.Second}, cfg.RabbitMQ.RetryDelays)
	assert.Equal(t, 4, cfg.RabbitMQ.Prefetch)
	assert.Equal(t, time.UTC, cfg.Scheduler.Location)
}

func TestLoadWorker_invalid(t *testing.T) {
	for name, tc := range map[string]struct{ key, value, want string }{
		"no rabbitmq url":    {"RABBITMQ_URL", "", "RABBITMQ_URL"},
		"http rabbitmq url":  {"RABBITMQ_URL", "http://u:secret@x/", "RABBITMQ_URL must be an amqp://"},
		"no redis url":       {"REDIS_URL", "", "REDIS_URL"},
		"bad redis url":      {"REDIS_URL", "postgres://u:secret@x/", "REDIS_URL must be a redis://"},
		"zero prefetch":      {"RABBITMQ_PREFETCH", "0", "RABBITMQ_PREFETCH"},
		"bad retry delays":   {"RABBITMQ_RETRY_DELAYS", "5s,soon", "RetryDelays"},
		"negative delay":     {"RABBITMQ_RETRY_DELAYS", "5s,-1s", "RABBITMQ_RETRY_DELAYS"},
		"zero timeout":       {"RABBITMQ_HANDLER_TIMEOUT", "0s", "RABBITMQ_HANDLER_TIMEOUT"},
		"huge batch":         {"OUTBOX_BATCH_SIZE", "5000", "OUTBOX_BATCH_SIZE"},
		"zero relay":         {"OUTBOX_RELAY_INTERVAL", "0s", "OUTBOX_RELAY_INTERVAL"},
		"zero retention":     {"OUTBOX_RETENTION_DAYS", "0", "OUTBOX_RETENTION_DAYS"},
		"processed too soon": {"PROCESSED_MESSAGES_RETENTION_DAYS", "0", "PROCESSED_MESSAGES_RETENTION_DAYS"},
		"bad timezone":       {"SCHEDULER_TIMEZONE", "Mars/Olympus", "SCHEDULER_TIMEZONE"},
		"zero lock ttl":      {"SCHEDULER_LOCK_TTL", "0s", "SCHEDULER_LOCK_TTL"},
		"no worker addr":     {"WORKER_HTTP_ADDR", " ", "WORKER_HTTP_ADDR"},
	} {
		t.Run(name, func(t *testing.T) {
			clearWorkerEnv(t)
			setWorkerRequired(t)
			t.Setenv(tc.key, tc.value)
			_, err := LoadWorker()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			assert.NotContains(t, err.Error(), "secret", "URLs hold passwords: never in errors")
		})
	}
}
