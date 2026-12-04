package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/config"
)

var discard = slog.New(slog.DiscardHandler)

func TestRun_usageErrors(t *testing.T) {
	for name, args := range map[string][]string{
		"no command":       nil,
		"unknown command":  {"sideways"},
		"create, no name":  {"create"},
		"create, bad name": {"create", "Create Listings"},
		"create, extra":    {"create", "a", "b"},
		"up, extra":        {"up", "now"},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			err := run(t.Context(), args, &out)
			assert.ErrorIs(t, err, errUsage)
		})
	}
}

func TestCreate_writesTimestampedSQLFile(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	require.NoError(t, create(dir, "create_listings", &out))

	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.Regexp(t, regexp.MustCompile(`/\d{14}_create_listings\.sql$`), files[0])

	b, err := os.ReadFile(files[0])
	require.NoError(t, err)
	assert.Contains(t, string(b), "-- +goose Up")
	assert.Contains(t, string(b), "-- +goose Down")
	assert.Contains(t, out.String(), "create_listings.sql")
}

func TestMigrate_resetOnlyLocal(t *testing.T) {
	for _, env := range []config.Env{config.EnvStaging, config.EnvProduction} {
		cfg := config.Tool{AppEnv: env}
		// Refused before connecting: the empty DB URL is never used.
		err := migrate(t.Context(), cfg, discard, "reset", &bytes.Buffer{})
		assert.ErrorIs(t, err, errResetNotLocal, env)
	}
}
