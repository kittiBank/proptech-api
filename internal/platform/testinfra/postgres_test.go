package testinfra

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPostgresImage_matchesCompose keeps integration tests on the same image as the local stack.
func TestPostgresImage_matchesCompose(t *testing.T) {
	compose, err := os.ReadFile("../../../compose.yaml")
	require.NoError(t, err)
	assert.True(t, strings.Contains(string(compose), "image: "+PostgresImage+"\n"),
		"compose.yaml postgres image differs from testinfra.PostgresImage (%s)", PostgresImage)
}
