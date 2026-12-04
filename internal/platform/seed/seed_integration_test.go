//go:build integration

package seed_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/internal/platform/config"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/ids"
	"github.com/kittiBank/proptech-api/internal/platform/seed"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

type thing struct {
	ID        uuid.UUID
	Title     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type thingFixture struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// thingsSeeder is what a module seeder looks like: load fixture → map to rows → Upsert.
func thingsSeeder(g *gorm.DB) seed.Seeder {
	return seed.Seeder{Name: "things", Run: func(ctx context.Context, fx seed.Fixtures) error {
		var in []thingFixture
		if err := fx.Load("things", &in); err != nil {
			return err
		}
		rows := make([]thing, 0, len(in))
		for _, f := range in {
			rows = append(rows, thing{ID: ids.Seed("thing", f.ID), Title: f.Title})
		}
		return seed.Upsert(db.Conn(ctx, g), rows)
	}}
}

func TestRunner_idempotentUpsertAndRollback(t *testing.T) {
	g := testinfra.StartDB(t)
	require.NoError(t, g.Exec(`CREATE TABLE things (
		id uuid PRIMARY KEY, title text NOT NULL,
		created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL)`).Error)
	ctx := t.Context()
	log := slog.New(slog.DiscardHandler)
	tx := db.NewTxManager(g)

	fsys := fstest.MapFS{"things.json": {Data: []byte(`[{"id":"p-1","title":"A"},{"id":"p-2","title":"B"}]`)}}
	run := func(extra ...seed.Seeder) error {
		r := seed.NewRunner(tx, seed.NewFixtures(fsys), log, append([]seed.Seeder{thingsSeeder(g)}, extra...)...)
		return r.Run(ctx, config.EnvLocal, nil)
	}
	titles := func() map[uuid.UUID]string {
		var rows []thing
		require.NoError(t, g.Order("title").Find(&rows).Error)
		out := map[uuid.UUID]string{}
		for _, r := range rows {
			out[r.ID] = r.Title
		}
		return out
	}

	require.NoError(t, run())
	require.NoError(t, run(), "second run updates in place")
	assert.Equal(t, map[uuid.UUID]string{ids.Seed("thing", "p-1"): "A", ids.Seed("thing", "p-2"): "B"}, titles())

	// A changed fixture is applied on the next run.
	fsys["things.json"] = &fstest.MapFile{Data: []byte(`[{"id":"p-1","title":"A2"},{"id":"p-2","title":"B"}]`)}
	require.NoError(t, run())
	assert.Equal(t, "A2", titles()[ids.Seed("thing", "p-1")])

	// A failing seeder rolls back everything written in the same run.
	fsys["things.json"] = &fstest.MapFile{Data: []byte(`[{"id":"p-3","title":"C"}]`)}
	boom := errors.New("boom")
	err := run(seed.Seeder{Name: "broken", Run: func(context.Context, seed.Fixtures) error { return boom }})
	assert.ErrorIs(t, err, boom)
	assert.Len(t, titles(), 2, "p-3 was rolled back")
}

func TestUpsert_manyRowsAreBatched(t *testing.T) {
	g := testinfra.StartDB(t)
	require.NoError(t, g.Exec(`CREATE TABLE things (
		id uuid PRIMARY KEY, title text NOT NULL,
		created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL)`).Error)

	rows := make([]thing, 1000)
	for i := range rows {
		rows[i] = thing{ID: ids.New(), Title: "t"}
	}
	require.NoError(t, seed.Upsert(g, rows))
	var n int64
	require.NoError(t, g.Model(&thing{}).Count(&n).Error)
	assert.Equal(t, int64(1000), n)
	assert.NoError(t, seed.Upsert(g, []thing(nil)), "empty is a no-op")
}
