// Package config loads all runtime configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"log/slog"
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
	// DocsEnabled serves Swagger UI (/docs) and the spec (/v1/openapi.yaml). Local and staging only.
	DocsEnabled bool `env:"DOCS_ENABLED" envDefault:"false"`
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

// validate checks values the env parser cannot (enums, ranges).
func (c Config) validate() error {
	var errs []error
	if !c.AppEnv.Valid() {
		errs = append(errs, fmt.Errorf("APP_ENV %q: want local, staging or production", c.AppEnv))
	}
	if strings.TrimSpace(c.HTTP.Addr) == "" {
		errs = append(errs, errors.New("HTTP_ADDR must not be empty"))
	}
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(c.Log.Level)); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL %q: want debug, info, warn or error", c.Log.Level))
	}
	if c.Log.Format != "json" && c.Log.Format != "text" {
		errs = append(errs, fmt.Errorf("LOG_FORMAT %q: want json or text", c.Log.Format))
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
