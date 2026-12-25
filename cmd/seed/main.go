// Command seed fills a local or staging database with the FE mock data (db/seed/fixtures).
//
//	seed                      run every seeder
//	seed -only catalog,content
//
// The schema must be up to date (`task migrate`). Refused in production. Reads APP_ENV, LOG_* and
// DB_* (config.LoadTool). Run it through `task seed`.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/db/migrations"
	"github.com/kittiBank/proptech-api/db/seed/fixtures"
	"github.com/kittiBank/proptech-api/internal/modules/catalog"
	"github.com/kittiBank/proptech-api/internal/modules/identity"
	"github.com/kittiBank/proptech-api/internal/platform/config"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/logger"
	"github.com/kittiBank/proptech-api/internal/platform/password"
	"github.com/kittiBank/proptech-api/internal/platform/seed"
)

// errPending stops a seed against a schema that is behind the code.
var errPending = errors.New("database has pending migrations: run `task migrate` first")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	only, err := parseArgs(args)
	if err != nil {
		return err
	}
	cfg, err := config.LoadTool()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	log, err := logger.New(os.Stderr, cfg.Log.Level, cfg.Log.Format)
	if err != nil {
		return fmt.Errorf("logger: %w", err)
	}
	return seedDB(ctx, cfg, log, only)
}

// parseArgs reads -only, a comma-separated list of seeder names.
func parseArgs(args []string) ([]string, error) {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	onlyFlag := fs.String("only", "", "comma-separated seeders to run (default: all)")
	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("usage: seed [-only name,name]: %w", err)
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("usage: seed [-only name,name]: unexpected %q", fs.Arg(0))
	}
	var only []string
	for name := range strings.SplitSeq(*onlyFlag, ",") {
		if name = strings.TrimSpace(name); name != "" {
			only = append(only, name)
		}
	}
	return only, nil
}

// seedDB checks the environment and schema, then runs the seeders in one transaction.
func seedDB(ctx context.Context, cfg config.Tool, log *slog.Logger, only []string) error {
	if cfg.AppEnv == config.EnvProduction {
		return seed.ErrProduction
	}
	g, err := db.Open(ctx, cfg.DB, "seed", log)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer func() { _ = db.Close(g) }()

	m, err := db.NewMigrator(g, migrations.FS, log)
	if err != nil {
		return err
	}
	pending, err := m.HasPending(ctx)
	if err != nil {
		return err
	}
	if pending {
		return errPending
	}

	r := seed.NewRunner(db.NewTxManager(g), seed.NewFixtures(fixtures.FS), log, seeders(g, cfg)...)
	return r.Run(ctx, cfg.AppEnv, only)
}

// seeders lists every module's seeder, dependencies first (identity before catalog).
// Each module that owns tables adds one here, e.g. catalog.Seeder(g).
func seeders(g *gorm.DB, cfg config.Tool) []seed.Seeder {
	return []seed.Seeder{
		identity.Seeder(g, password.NewHasher(cfg.Password.Params())),
		catalog.Seeder(g),
	}
}
