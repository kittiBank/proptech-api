// Package config loads all runtime configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

// Env is the deployment environment the process runs in.
type Env string

// Known environments; the value of APP_ENV.
const (
	EnvLocal      Env = "local"
	EnvStaging    Env = "staging"
	EnvProduction Env = "production"
)

// Valid reports whether e is a known environment.
func (e Env) Valid() bool {
	switch e {
	case EnvLocal, EnvStaging, EnvProduction:
		return true
	}
	return false
}

// Config is every setting the API and worker read at startup.
type Config struct {
	AppEnv           Env           `env:"APP_ENV,required,notEmpty"`
	HTTP             HTTP          `envPrefix:"HTTP_"`
	ShutdownTimeout  time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"15s"`
	ReadinessTimeout time.Duration `env:"READINESS_TIMEOUT" envDefault:"2s"`
	Log              Log           `envPrefix:"LOG_"`
	CORS             CORS          `envPrefix:"CORS_"`
	DB               DB            `envPrefix:"DB_"`
	// DocsEnabled serves Swagger UI (/docs) and the spec (/v1/openapi.yaml). Local and staging only.
	DocsEnabled  bool         `env:"DOCS_ENABLED" envDefault:"false"`
	Redis        Redis        `envPrefix:"REDIS_"`
	Storage      Storage      `envPrefix:"STORAGE_"`
	Encryption   Encryption   `envPrefix:"ENCRYPTION_"`
	Integrations Integrations `envPrefix:"INTEGRATION_"`
	Dev          Dev          `envPrefix:"DEV_"`
	Session      Session      `envPrefix:"SESSION_"`
	Password     Password     `envPrefix:"PASSWORD_ARGON2_"`
	Auth         Auth         `envPrefix:"AUTH_"`
	Legal        Legal        `envPrefix:"LEGAL_"`
	Account      Account      `envPrefix:"ACCOUNT_"`
	Notification Notification `envPrefix:"NOTIFICATION_DEFAULT_"`
	Catalog      Catalog      `envPrefix:"CATALOG_"`
}

// HTTP holds the API server settings.
type HTTP struct {
	Addr              string        `env:"ADDR" envDefault:":8080"`
	ReadHeaderTimeout time.Duration `env:"READ_HEADER_TIMEOUT" envDefault:"5s"`
	ReadTimeout       time.Duration `env:"READ_TIMEOUT" envDefault:"15s"`
	WriteTimeout      time.Duration `env:"WRITE_TIMEOUT" envDefault:"30s"`
	IdleTimeout       time.Duration `env:"IDLE_TIMEOUT" envDefault:"60s"`
	// MaxBodyBytes caps request bodies; files go straight to object storage, so JSON bodies stay small.
	MaxBodyBytes int64 `env:"MAX_BODY_BYTES" envDefault:"1048576"`
	// ShutdownTimeout is copied from Config.ShutdownTimeout so the server has everything it needs in one struct.
	ShutdownTimeout time.Duration
}

// CORS holds the browser origins allowed to call the API with cookies.
type CORS struct {
	// AllowedOrigins differ per environment (web + admin sites), so there is no default.
	AllowedOrigins []string      `env:"ALLOWED_ORIGINS,required,notEmpty" envSeparator:","`
	MaxAge         time.Duration `env:"MAX_AGE" envDefault:"10m"`
}

// DB holds the Postgres connection and pool settings.
type DB struct {
	// URL is a postgres:// connection string; it carries the password, so it is never logged.
	URL          string `env:"URL,required,notEmpty"`
	MaxOpenConns int    `env:"MAX_OPEN_CONNS" envDefault:"20"`
	MaxIdleConns int    `env:"MAX_IDLE_CONNS" envDefault:"10"`
	// ConnMaxLifetime recycles connections so Postgres restarts and failovers are picked up.
	ConnMaxLifetime time.Duration `env:"CONN_MAX_LIFETIME" envDefault:"30m"`
	ConnMaxIdleTime time.Duration `env:"CONN_MAX_IDLE_TIME" envDefault:"5m"`
	// SlowQuery logs queries slower than this at WARN (NFR-02: p95 reads < 200 ms).
	SlowQuery time.Duration `env:"SLOW_QUERY" envDefault:"200ms"`
}

// Tool is the config for the command-line tools (cmd/migrate, cmd/seed): no HTTP settings.
type Tool struct {
	AppEnv Env `env:"APP_ENV,required,notEmpty"`
	Log    Log `envPrefix:"LOG_"`
	DB     DB  `envPrefix:"DB_"`
	// Password hashes the seeded demo account.
	Password Password `envPrefix:"PASSWORD_ARGON2_"`
}

// Worker is the config for cmd/worker: consumers, outbox relay, scheduler and a small health server.
type Worker struct {
	AppEnv Env `env:"APP_ENV,required,notEmpty"`
	Log    Log `envPrefix:"LOG_"`
	DB     DB  `envPrefix:"DB_"`
	// HTTPAddr serves /healthz and /readyz only (Compose healthcheck); never exposed outside.
	HTTPAddr          string            `env:"WORKER_HTTP_ADDR" envDefault:":8081"`
	ShutdownTimeout   time.Duration     `env:"SHUTDOWN_TIMEOUT" envDefault:"15s"`
	ReadinessTimeout  time.Duration     `env:"READINESS_TIMEOUT" envDefault:"2s"`
	RabbitMQ          RabbitMQ          `envPrefix:"RABBITMQ_"`
	Redis             Redis             `envPrefix:"REDIS_"`
	Outbox            Outbox            `envPrefix:"OUTBOX_"`
	ProcessedMessages ProcessedMessages `envPrefix:"PROCESSED_MESSAGES_"`
	Scheduler         Scheduler         `envPrefix:"SCHEDULER_"`
	SMTP              SMTP              `envPrefix:"SMTP_"`
	Integrations      Integrations      `envPrefix:"INTEGRATION_"`
	// Auth: emailed link lifetimes for the identity mailer.
	Auth Auth `envPrefix:"AUTH_"`
	// Account: data export links, deletion grace period and sweep time.
	Account Account `envPrefix:"ACCOUNT_"`
	// Notification: default switches, written into data exports.
	Notification Notification `envPrefix:"NOTIFICATION_DEFAULT_"`
	// Storage holds data exports and profile photos.
	Storage Storage `envPrefix:"STORAGE_"`
	// WebURL is the site the emailed links open.
	WebURL string `env:"WEB_URL,required,notEmpty"`
}

// RabbitMQ holds the broker connection and consumer settings.
type RabbitMQ struct {
	// URL is an amqp:// URL; it carries the password, so it is never logged.
	URL string `env:"URL,required,notEmpty"`
	// Prefetch is how many unacked messages each queue holds, and how many it handles at once.
	Prefetch       int           `env:"PREFETCH" envDefault:"10"`
	HandlerTimeout time.Duration `env:"HANDLER_TIMEOUT" envDefault:"30s"`
	// RetryDelays: one retry per delay, then the DLQ (3 delays = 4 tries).
	RetryDelays []time.Duration `env:"RETRY_DELAYS" envDefault:"5s,1m,10m" envSeparator:","`
}

// Redis holds the Redis connection.
type Redis struct {
	// URL is a redis:// URL; it carries the password, so it is never logged.
	URL string `env:"URL,required,notEmpty"`
}

// Outbox holds the relay and cleanup settings.
type Outbox struct {
	RelayInterval time.Duration `env:"RELAY_INTERVAL" envDefault:"1s"`
	BatchSize     int           `env:"BATCH_SIZE" envDefault:"100"`
	// RetentionDays keeps sent rows this long (debugging); unsent rows are never deleted.
	RetentionDays int    `env:"RETENTION_DAYS" envDefault:"7"`
	CleanupCron   string `env:"CLEANUP_CRON" envDefault:"0 3 * * *"`
}

// ProcessedMessages holds the idempotency record cleanup settings.
type ProcessedMessages struct {
	RetentionDays int    `env:"RETENTION_DAYS" envDefault:"30"`
	CleanupCron   string `env:"CLEANUP_CRON" envDefault:"30 3 * * *"`
}

// Scheduler holds the periodic job settings.
type Scheduler struct {
	// Timezone the cron times are read in (IANA name).
	Timezone string `env:"TIMEZONE" envDefault:"Asia/Bangkok"`
	// LockTTL: how long a run's Redis lock lives; longer than clock drift, shorter than the most frequent job.
	LockTTL time.Duration `env:"LOCK_TTL" envDefault:"30s"`
	// Location is Timezone, loaded by LoadWorker.
	Location *time.Location `env:"-"`
}

// Log holds the logger settings.
type Log struct {
	Level  string `env:"LEVEL" envDefault:"info"`
	Format string `env:"FORMAT" envDefault:"json"`
}

// Load reads the config from the environment and fails fast on missing or invalid values.
func Load() (Config, error) {
	cfg, err := env.ParseAs[Config]()
	if err != nil {
		return Config{}, fmt.Errorf("parse env: %w", err)
	}
	cfg.HTTP.ShutdownTimeout = cfg.ShutdownTimeout
	if err := cfg.validate(); err != nil {
		return Config{}, fmt.Errorf("invalid config: %w", err)
	}
	return cfg, nil
}

// LoadTool reads the smaller config the command-line tools need and fails fast on invalid values.
func LoadTool() (Tool, error) {
	cfg, err := env.ParseAs[Tool]()
	if err != nil {
		return Tool{}, fmt.Errorf("parse env: %w", err)
	}
	if err := errors.Join(validateEnv(cfg.AppEnv), cfg.Log.validate(), cfg.DB.validate(), cfg.Password.Params().Validate()); err != nil {
		return Tool{}, fmt.Errorf("invalid config: %w", err)
	}
	return cfg, nil
}

// LoadWorker reads the worker config and fails fast on missing or invalid values.
func LoadWorker() (Worker, error) {
	cfg, err := env.ParseAs[Worker]()
	if err != nil {
		return Worker{}, fmt.Errorf("parse env: %w", err)
	}
	loc, locErr := time.LoadLocation(cfg.Scheduler.Timezone)
	if locErr != nil {
		locErr = fmt.Errorf("SCHEDULER_TIMEZONE %q: want an IANA zone like Asia/Bangkok", cfg.Scheduler.Timezone)
	}
	cfg.Scheduler.Location = loc
	if err := errors.Join(locErr, cfg.validate()); err != nil {
		return Worker{}, fmt.Errorf("invalid config: %w", err)
	}
	return cfg, nil
}

func (w Worker) validate() error {
	errs := []error{validateEnv(w.AppEnv), w.Log.validate(), w.DB.validate(), w.Redis.validate(),
		w.Integrations.Modes().Validate(w.AppEnv == EnvProduction), w.Auth.validate(), validateWebURL(w.WebURL),
		w.Account.validate(), w.Notification.validate(), w.Storage.validate()}
	if strings.TrimSpace(w.HTTPAddr) == "" {
		errs = append(errs, errors.New("WORKER_HTTP_ADDR must not be empty"))
	}
	// Only the scheme is reported: the URLs hold passwords.
	if u, err := url.Parse(w.RabbitMQ.URL); err != nil || (u.Scheme != "amqp" && u.Scheme != "amqps") {
		errs = append(errs, errors.New("RABBITMQ_URL must be an amqp:// URL"))
	}
	if w.RabbitMQ.Prefetch < 1 || w.RabbitMQ.Prefetch > 1000 {
		errs = append(errs, errors.New("RABBITMQ_PREFETCH must be between 1 and 1000"))
	}
	if len(w.RabbitMQ.RetryDelays) == 0 {
		errs = append(errs, errors.New("RABBITMQ_RETRY_DELAYS needs at least one delay"))
	}
	for _, d := range w.RabbitMQ.RetryDelays {
		if d <= 0 {
			errs = append(errs, errors.New("RABBITMQ_RETRY_DELAYS must all be > 0"))
			break
		}
	}
	if w.Outbox.BatchSize < 1 || w.Outbox.BatchSize > 1000 {
		errs = append(errs, errors.New("OUTBOX_BATCH_SIZE must be between 1 and 1000"))
	}
	for name, n := range map[string]int{
		"OUTBOX_RETENTION_DAYS":             w.Outbox.RetentionDays,
		"PROCESSED_MESSAGES_RETENTION_DAYS": w.ProcessedMessages.RetentionDays,
	} {
		if n < 1 {
			errs = append(errs, fmt.Errorf("%s must be >= 1", name))
		}
	}
	for name, d := range map[string]time.Duration{
		"RABBITMQ_HANDLER_TIMEOUT": w.RabbitMQ.HandlerTimeout,
		"OUTBOX_RELAY_INTERVAL":    w.Outbox.RelayInterval,
		"SCHEDULER_LOCK_TTL":       w.Scheduler.LockTTL,
		"SHUTDOWN_TIMEOUT":         w.ShutdownTimeout,
		"READINESS_TIMEOUT":        w.ReadinessTimeout,
	} {
		if d <= 0 {
			errs = append(errs, fmt.Errorf("%s must be > 0", name))
		}
	}
	return errors.Join(errs...)
}

// validate checks values the env parser cannot (enums, ranges).
func (c Config) validate() error {
	errs := []error{validateEnv(c.AppEnv), c.Log.validate(), c.DB.validate(), c.Redis.validate(),
		c.Storage.validate(), c.Dev.validate(c.AppEnv), c.Integrations.Modes().Validate(c.AppEnv == EnvProduction),
		c.Session.validate(c.AppEnv), c.Password.Params().Validate(), c.Auth.validate(),
		c.Account.validate(), c.Notification.validate(), c.Catalog.validate()}
	if strings.TrimSpace(c.HTTP.Addr) == "" {
		errs = append(errs, errors.New("HTTP_ADDR must not be empty"))
	}
	for name, d := range map[string]time.Duration{
		"HTTP_READ_HEADER_TIMEOUT": c.HTTP.ReadHeaderTimeout,
		"HTTP_READ_TIMEOUT":        c.HTTP.ReadTimeout,
		"HTTP_WRITE_TIMEOUT":       c.HTTP.WriteTimeout,
		"HTTP_IDLE_TIMEOUT":        c.HTTP.IdleTimeout,
		"SHUTDOWN_TIMEOUT":         c.ShutdownTimeout,
		"READINESS_TIMEOUT":        c.ReadinessTimeout,
		"CORS_MAX_AGE":             c.CORS.MaxAge,
	} {
		if d <= 0 {
			errs = append(errs, fmt.Errorf("%s must be > 0", name))
		}
	}
	if c.DocsEnabled && c.AppEnv == EnvProduction {
		errs = append(errs, errors.New("DOCS_ENABLED must be false in production"))
	}
	if c.HTTP.MaxBodyBytes <= 0 {
		errs = append(errs, errors.New("HTTP_MAX_BODY_BYTES must be > 0"))
	}
	return errors.Join(errs...)
}

func validateEnv(e Env) error {
	if !e.Valid() {
		return fmt.Errorf("APP_ENV %q: want local, staging or production", e)
	}
	return nil
}

func (l Log) validate() error {
	var errs []error
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(l.Level)); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL %q: want debug, info, warn or error", l.Level))
	}
	if l.Format != "json" && l.Format != "text" {
		errs = append(errs, fmt.Errorf("LOG_FORMAT %q: want json or text", l.Format))
	}
	return errors.Join(errs...)
}

func (d DB) validate() error {
	var errs []error
	// Only the scheme is reported: the URL holds the password.
	if u, err := url.Parse(d.URL); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		errs = append(errs, errors.New("DB_URL must be a postgres:// URL"))
	}
	if d.MaxOpenConns <= 0 {
		errs = append(errs, errors.New("DB_MAX_OPEN_CONNS must be > 0"))
	}
	if d.MaxIdleConns < 0 || d.MaxIdleConns > d.MaxOpenConns {
		errs = append(errs, errors.New("DB_MAX_IDLE_CONNS must be between 0 and DB_MAX_OPEN_CONNS"))
	}
	for name, v := range map[string]time.Duration{
		"DB_CONN_MAX_LIFETIME":  d.ConnMaxLifetime,
		"DB_CONN_MAX_IDLE_TIME": d.ConnMaxIdleTime,
		"DB_SLOW_QUERY":         d.SlowQuery,
	} {
		if v <= 0 {
			errs = append(errs, fmt.Errorf("%s must be > 0", name))
		}
	}
	return errors.Join(errs...)
}
