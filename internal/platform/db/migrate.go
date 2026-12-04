package db

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
	"gorm.io/gorm"
)

// MigrationStatus is one migration and whether it is applied.
type MigrationStatus struct {
	Version   int64
	Name      string
	AppliedAt time.Time // zero when pending
}

// Applied reports whether the migration ran.
func (s MigrationStatus) Applied() bool { return !s.AppliedAt.IsZero() }

// Migrator runs the goose SQL migrations (db/migrations). A Postgres advisory lock lets only one
// process migrate at a time, so several containers can run `migrate up` on start.
type Migrator struct {
	p   *goose.Provider
	log *slog.Logger
}

// NewMigrator returns a Migrator for the migrations in fsys (migrations.FS in the binaries).
func NewMigrator(g *gorm.DB, fsys fs.FS, log *slog.Logger) (*Migrator, error) {
	sqlDB, err := g.DB()
	if err != nil {
		return nil, fmt.Errorf("get sql.DB: %w", err)
	}
	return newMigrator(sqlDB, fsys, log)
}

func newMigrator(sqlDB *sql.DB, fsys fs.FS, log *slog.Logger) (*Migrator, error) {
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, fmt.Errorf("migration lock: %w", err)
	}
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, fsys,
		goose.WithSessionLocker(locker),
		goose.WithDisableGlobalRegistry(true),
	)
	if err != nil {
		return nil, fmt.Errorf("goose provider: %w", err)
	}
	return &Migrator{p: p, log: log}, nil
}

// Up applies every pending migration.
func (m *Migrator) Up(ctx context.Context) error {
	res, err := m.p.Up(ctx)
	for _, r := range res {
		m.logResult(ctx, "applied", r)
	}
	if err != nil {
		return fmt.Errorf("migrate up: %w", err)
	}
	if len(res) == 0 {
		m.log.InfoContext(ctx, "schema up to date")
	}
	return nil
}

// Down rolls back the latest applied migration.
func (m *Migrator) Down(ctx context.Context) error {
	r, err := m.p.Down(ctx)
	if r != nil {
		m.logResult(ctx, "rolled back", r)
	}
	if err != nil {
		return fmt.Errorf("migrate down: %w", err)
	}
	return nil
}

// Reset rolls back every migration (empty schema). Local use only; the caller enforces that.
func (m *Migrator) Reset(ctx context.Context) error {
	res, err := m.p.DownTo(ctx, 0)
	for _, r := range res {
		m.logResult(ctx, "rolled back", r)
	}
	if err != nil {
		return fmt.Errorf("migrate reset: %w", err)
	}
	return nil
}

// Status lists every migration in version order.
func (m *Migrator) Status(ctx context.Context) ([]MigrationStatus, error) {
	st, err := m.p.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("migrate status: %w", err)
	}
	out := make([]MigrationStatus, 0, len(st))
	for _, s := range st {
		out = append(out, MigrationStatus{Version: s.Source.Version, Name: path.Base(s.Source.Path), AppliedAt: s.AppliedAt})
	}
	return out, nil
}

// HasPending reports whether some migration is not applied yet.
func (m *Migrator) HasPending(ctx context.Context) (bool, error) {
	ok, err := m.p.HasPending(ctx)
	if err != nil {
		return false, fmt.Errorf("check pending migrations: %w", err)
	}
	return ok, nil
}

func (m *Migrator) logResult(ctx context.Context, verb string, r *goose.MigrationResult) {
	attrs := []any{"version", r.Source.Version, "name", path.Base(r.Source.Path), "took", r.Duration}
	if r.Error != nil {
		m.log.ErrorContext(ctx, "migration failed", append(attrs, "error", r.Error)...)
		return
	}
	m.log.InfoContext(ctx, "migration "+verb, attrs...)
}
