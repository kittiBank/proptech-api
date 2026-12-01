//go:build integration

package testinfra

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStartPostgres(t *testing.T) {
	pg := StartPostgres(t)

	assert.True(t, strings.HasPrefix(pg.DSN, "postgres://"), "DSN = %q", pg.DSN)
	assert.Contains(t, pg.DSN, "sslmode=disable")

	out, err := pg.Exec(t.Context(), "SELECT postgis_lib_version()")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "3.6"), "PostGIS version = %q", out)

	out, err = pg.Exec(t.Context(), "SELECT count(*) FROM pg_available_extensions WHERE name = 'pg_trgm'")
	require.NoError(t, err)
	assert.Equal(t, "1", out)
}
