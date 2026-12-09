//go:build integration

package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/db/migrations"
	"github.com/kittiBank/proptech-api/internal/platform/config"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

func TestSeedDB(t *testing.T) {
	pg := testinfra.StartPostgres(t)
	cfg := config.Tool{AppEnv: config.EnvLocal, DB: testinfra.DBConfig(pg.DSN),
		Password: config.Password{MemoryKiB: 1024, Iterations: 1, Parallelism: 1}}
	ctx := t.Context()

	assert.ErrorIs(t, seedDB(ctx, cfg, discard, nil), errPending, "fresh database")

	g, err := db.Open(ctx, cfg.DB, "test", discard)
	require.NoError(t, err)
	defer db.Close(g)
	m, err := db.NewMigrator(g, migrations.FS, discard)
	require.NoError(t, err)
	require.NoError(t, m.Up(ctx))

	assert.NoError(t, seedDB(ctx, cfg, discard, nil), "migrated: every registered seeder runs")
	assert.ErrorContains(t, seedDB(ctx, cfg, discard, []string{"nope"}), `unknown seeder "nope"`)
}
