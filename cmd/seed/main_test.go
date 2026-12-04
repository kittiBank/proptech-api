package main

import (
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/config"
	"github.com/kittiBank/proptech-api/internal/platform/seed"
)

var discard = slog.New(slog.DiscardHandler)

func TestParseArgs(t *testing.T) {
	only, err := parseArgs(nil)
	require.NoError(t, err)
	assert.Empty(t, only)

	only, err = parseArgs([]string{"-only", "identity, catalog,"})
	require.NoError(t, err)
	assert.Equal(t, []string{"identity", "catalog"}, only)

	_, err = parseArgs([]string{"-nope"})
	assert.Error(t, err)
	_, err = parseArgs([]string{"extra"})
	assert.Error(t, err)
}

func TestSeedDB_refusesProductionBeforeConnecting(t *testing.T) {
	// The empty DB URL would fail to connect; the env check comes first.
	err := seedDB(t.Context(), config.Tool{AppEnv: config.EnvProduction}, discard, nil)
	assert.ErrorIs(t, err, seed.ErrProduction)
}
