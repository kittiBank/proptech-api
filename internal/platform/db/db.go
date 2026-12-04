// Package db opens the Postgres connection (GORM over pgx), runs transactions and goose migrations.
package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/kittiBank/proptech-api/internal/platform/config"
	"github.com/kittiBank/proptech-api/internal/platform/health"
)

// Open connects to Postgres, sets the pool limits and pings it. app names the process
// (api, worker, migrate, seed) in pg_stat_activity. The caller closes it with Close.
//
// Every session runs in UTC. SQL is logged only when slow (cfg.SlowQuery) or failing, and
// with placeholders instead of values, so no personal data or ciphertext reaches the logs.
func Open(ctx context.Context, cfg config.DB, app string, log *slog.Logger) (*gorm.DB, error) {
	pgxCfg, err := pgx.ParseConfig(cfg.URL)
	if err != nil {
		// pgx parse errors can quote the URL, password included.
		return nil, errors.New("parse DB_URL: invalid connection string")
	}
	pgxCfg.RuntimeParams["timezone"] = "UTC"
	pgxCfg.RuntimeParams["application_name"] = "proptech-" + app

	sqlDB := stdlib.OpenDB(*pgxCfg)
	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	sqlDB.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)

	g, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{
		Logger: gormlogger.NewSlogLogger(log, gormlogger.Config{
			SlowThreshold:             cfg.SlowQuery,
			IgnoreRecordNotFoundError: true,
			ParameterizedQueries:      true,
			LogLevel:                  gormlogger.Warn,
		}),
		// Writes outside TxManager.Do are single statements; no need to wrap each one in BEGIN/COMMIT.
		SkipDefaultTransaction: true,
		// Turns Postgres errors into gorm.ErrDuplicatedKey, gorm.ErrForeignKeyViolated, …
		TranslateError: true,
		// Fills created_at/updated_at left empty. Postgres keeps microseconds, so drop the nanoseconds
		// a value would lose on the round trip. Services that need a testable time set it from clock.Clock.
		NowFunc:              func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) },
		DisableAutomaticPing: true,
	})
	if err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("open gorm: %w", err)
	}
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return g, nil
}

// Close closes the connection pool behind g.
func Close(g *gorm.DB) error {
	sqlDB, err := g.DB()
	if err != nil {
		return fmt.Errorf("get sql.DB: %w", err)
	}
	return sqlDB.Close()
}

// HealthCheck returns the /readyz check for Postgres.
func HealthCheck(g *gorm.DB) (health.Checker, error) {
	sqlDB, err := g.DB()
	if err != nil {
		return nil, fmt.Errorf("get sql.DB: %w", err)
	}
	return health.CheckFunc("postgres", sqlDB.PingContext), nil
}
