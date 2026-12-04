// Package seed fills a local or staging database with the FE mock data, so the API serves what
// the FE was built against (NFR-07).
//
// The data comes from JSON fixtures exported from proptech-web (`task seed:export` →
// db/seed/fixtures). Each module that owns tables registers a Seeder in cmd/seed; the runner
// applies them in order in one transaction. Seeders must be idempotent: rows get stable ids from
// ids.Seed and are written with Upsert, so `task seed` can run again after the fixtures change.
package seed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/kittiBank/proptech-api/internal/platform/config"
)

// ErrProduction is returned when seeding is asked for in production.
var ErrProduction = errors.New("seeding is refused in production")

// Fixtures reads the exported JSON fixtures.
type Fixtures struct {
	fsys fs.FS
}

// NewFixtures returns Fixtures reading from fsys (fixtures.FS in cmd/seed).
func NewFixtures(fsys fs.FS) Fixtures {
	return Fixtures{fsys: fsys}
}

// Load decodes the fixture <name>.json into v. Fields v doesn't declare are ignored: the
// fixtures carry the full FE DTOs and each seeder reads what its tables need.
func (f Fixtures) Load(name string, v any) error {
	file := name + ".json"
	if !fs.ValidPath(file) || file != path.Base(file) {
		return fmt.Errorf("fixture %q: want a plain name", name)
	}
	b, err := fs.ReadFile(f.fsys, file)
	if err != nil {
		return fmt.Errorf("read fixture %s: %w", file, err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("decode fixture %s: %w", file, err)
	}
	return nil
}

// Seeder fills one module's tables. Run writes through db.Conn(ctx, g), which picks up the
// runner's transaction from ctx.
type Seeder struct {
	Name string // module name, used by `task seed -- -only catalog`
	Run  func(ctx context.Context, fx Fixtures) error
}

// Transactor runs fn in one database transaction (db.TxManager).
type Transactor interface {
	Do(ctx context.Context, fn func(ctx context.Context) error) error
}

// Runner applies the registered seeders.
type Runner struct {
	tx      Transactor
	fx      Fixtures
	log     *slog.Logger
	seeders []Seeder
}

// NewRunner returns a Runner for seeders, applied in the given order (dependencies first:
// identity before catalog). It panics on a duplicate, unnamed or empty seeder, which is a
// wiring bug caught at startup.
func NewRunner(tx Transactor, fx Fixtures, log *slog.Logger, seeders ...Seeder) *Runner {
	seen := make(map[string]bool, len(seeders))
	for _, s := range seeders {
		if s.Name == "" || s.Run == nil {
			panic(fmt.Sprintf("seed: seeder %q needs a name and a Run func", s.Name))
		}
		if seen[s.Name] {
			panic(fmt.Sprintf("seed: seeder %q registered twice", s.Name))
		}
		seen[s.Name] = true
	}
	return &Runner{tx: tx, fx: fx, log: log, seeders: seeders}
}

// Run applies the seeders named in only (all when empty) in one transaction: either every
// seeder's data is written or none. It refuses to run in production.
func (r *Runner) Run(ctx context.Context, env config.Env, only []string) error {
	if env == config.EnvProduction {
		return ErrProduction
	}
	selected, err := r.pick(only)
	if err != nil {
		return err
	}
	if len(selected) == 0 {
		r.log.InfoContext(ctx, "no seeders registered")
		return nil
	}
	return r.tx.Do(ctx, func(ctx context.Context) error {
		for _, s := range selected {
			start := time.Now()
			if err := s.Run(ctx, r.fx); err != nil {
				return fmt.Errorf("seed %s: %w", s.Name, err)
			}
			r.log.InfoContext(ctx, "seeded", "seeder", s.Name, "took", time.Since(start))
		}
		return nil
	})
}

func (r *Runner) pick(only []string) ([]Seeder, error) {
	if len(only) == 0 {
		return r.seeders, nil
	}
	for _, name := range only {
		if !slices.ContainsFunc(r.seeders, func(s Seeder) bool { return s.Name == name }) {
			return nil, fmt.Errorf("unknown seeder %q", name)
		}
	}
	var out []Seeder
	for _, s := range r.seeders {
		if slices.Contains(only, s.Name) {
			out = append(out, s)
		}
	}
	return out, nil
}

// upsertBatch keeps each INSERT well under Postgres' 65 535 bind parameters.
const upsertBatch = 200

// Upsert inserts rows, or overwrites every column of a row whose primary key exists, so a
// re-run applies fixture changes instead of failing or duplicating.
func Upsert[T any](g *gorm.DB, rows []T) error {
	if len(rows) == 0 {
		return nil
	}
	return g.Clauses(clause.OnConflict{UpdateAll: true}).CreateInBatches(rows, upsertBatch).Error
}
