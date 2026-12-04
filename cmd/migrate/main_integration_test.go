//go:build integration

package main

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/config"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

func TestMigrate_upStatusReset(t *testing.T) {
	pg := testinfra.StartPostgres(t)
	cfg := config.Tool{AppEnv: config.EnvLocal, DB: testinfra.DBConfig(pg.DSN)}
	ctx := t.Context()
	status := func() string {
		var out bytes.Buffer
		require.NoError(t, migrate(ctx, cfg, discard, "status", &out))
		return out.String()
	}

	assert.Regexp(t, `pending\s+-\s+20261202090000_baseline\.sql`, status())
	require.NoError(t, migrate(ctx, cfg, discard, "up", &bytes.Buffer{}))
	assert.Regexp(t, `applied\s+\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\s+20261202090000_baseline\.sql`, status())
	require.NoError(t, migrate(ctx, cfg, discard, "reset", &bytes.Buffer{}))
	assert.NotContains(t, status(), "applied")
}
