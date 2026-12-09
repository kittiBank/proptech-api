package testinfra

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestImages_matchCompose keeps integration tests on the same images as the local stack.
func TestImages_matchCompose(t *testing.T) {
	compose, err := os.ReadFile("../../../compose.yaml")
	require.NoError(t, err)
	for _, img := range []string{PostgresImage, RabbitMQImage, RedisImage, MailpitImage, MinIOImage} {
		assert.True(t, strings.Contains(string(compose), "image: "+img+"\n"),
			"compose.yaml has no service with testinfra image %s", img)
	}
}
