package testinfra

import (
	"log/slog"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/db/migrations"
	"github.com/kittiBank/proptech-api/internal/platform/config"
	"github.com/kittiBank/proptech-api/internal/platform/db"
)

// DBConfig returns pool settings for tests against dsn.
func DBConfig(dsn string) config.DB {
	return config.DB{
		URL:             dsn,
		MaxOpenConns:    10,
		MaxIdleConns:    2,
		ConnMaxLifetime: time.Minute,
		ConnMaxIdleTime: time.Minute,
		SlowQuery:       time.Second,
	}
}

// StartDB starts a PostGIS container, applies every migration and returns a GORM handle.
// Container and pool are closed when t finishes. Repository integration tests start here.
func StartDB(t testing.TB) *gorm.DB {
	t.Helper()
	pg := StartPostgres(t)
	log := slog.New(slog.DiscardHandler)

	g, err := db.Open(t.Context(), DBConfig(pg.DSN), "test", log)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close(g) })

	m, err := db.NewMigrator(g, migrations.FS, log)
	if err != nil {
		t.Fatalf("migrator: %v", err)
	}
	if err := m.Up(t.Context()); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	return g
}
