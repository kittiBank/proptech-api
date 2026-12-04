// Command migrate applies the goose SQL migrations embedded from db/migrations.
//
//	migrate up              apply every pending migration
//	migrate down            roll back the latest migration
//	migrate status          list migrations and whether they are applied
//	migrate reset           roll back everything (APP_ENV=local only)
//	migrate create <name>   write db/migrations/<timestamp>_<name>.sql (no database needed)
//
// Reads APP_ENV, LOG_* and DB_* (config.LoadTool). Run it through `task migrate…`.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"text/tabwriter"

	"github.com/pressly/goose/v3"

	"github.com/kittiBank/proptech-api/db/migrations"
	"github.com/kittiBank/proptech-api/internal/platform/config"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
)

const usage = "usage: migrate up | down | status | reset | create <name>"

// migrationsDir is where `create` writes, relative to the repo root (Taskfile runs from there).
const migrationsDir = "db/migrations"

var (
	errUsage         = errors.New(usage)
	errResetNotLocal = errors.New("reset drops the whole schema: refused unless APP_ENV=local")
	validName        = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
}

// run checks the arguments, then runs one command.
func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	cmd := args[0]
	switch cmd {
	case "create":
		if len(args) != 2 || !validName.MatchString(args[1]) {
			return fmt.Errorf("%w (name: lowercase snake_case, e.g. create_listings)", errUsage)
		}
		return create(migrationsDir, args[1], out)
	case "up", "down", "status", "reset":
		if len(args) != 1 {
			return errUsage
		}
	default:
		return errUsage
	}

	cfg, err := config.LoadTool()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	log, err := logger.New(os.Stderr, cfg.Log.Level, cfg.Log.Format)
	if err != nil {
		return fmt.Errorf("logger: %w", err)
	}
	return migrate(ctx, cfg, log, cmd, out)
}

// create writes an empty timestamped migration into dir.
func create(dir, name string, out io.Writer) error {
	goose.SetLogger(goose.NopLogger())
	before, _ := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err := goose.Create(nil, dir, name, "sql"); err != nil {
		return fmt.Errorf("create migration: %w", err)
	}
	after, _ := filepath.Glob(filepath.Join(dir, "*.sql"))
	for _, f := range after {
		if !slices.Contains(before, f) {
			_, _ = fmt.Fprintln(out, "created", f)
		}
	}
	return nil
}

// migrate connects and runs up, down, status or reset.
func migrate(ctx context.Context, cfg config.Tool, log *slog.Logger, cmd string, out io.Writer) error {
	if cmd == "reset" && cfg.AppEnv != config.EnvLocal {
		return errResetNotLocal
	}
	g, err := db.Open(ctx, cfg.DB, "migrate", log)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer func() { _ = db.Close(g) }()

	m, err := db.NewMigrator(g, migrations.FS, log)
	if err != nil {
		return err
	}
	switch cmd {
	case "up":
		return m.Up(ctx)
	case "down":
		return m.Down(ctx)
	case "reset":
		return m.Reset(ctx)
	default:
		return printStatus(ctx, m, out)
	}
}

func printStatus(ctx context.Context, m *db.Migrator, out io.Writer) error {
	st, err := m.Status(ctx)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "STATE\tAPPLIED AT (UTC)\tMIGRATION")
	for _, s := range st {
		state, at := "pending", "-"
		if s.Applied() {
			state, at = "applied", s.AppliedAt.UTC().Format("2006-01-02 15:04:05")
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", state, at, s.Name)
	}
	return w.Flush()
}
