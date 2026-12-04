package ids

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNew_isV7AndSortable(t *testing.T) {
	a, b := New(), New()
	assert.Equal(t, uuid.Version(7), a.Version())
	assert.NotEqual(t, a, b)
	// UUIDv7 starts with a millisecond timestamp, so ids created later sort later (good B-tree locality).
	assert.LessOrEqual(t, a.String()[:12], b.String()[:12])
}

func TestSeed_isStableAndScopedByKind(t *testing.T) {
	a := Seed("listing", "p-1001")
	assert.Equal(t, a, Seed("listing", "p-1001"), "same FE id → same UUID on every seed run")
	assert.Equal(t, uuid.Version(5), a.Version())
	assert.NotEqual(t, a, Seed("listing", "p-1002"))
	assert.NotEqual(t, a, Seed("project", "p-1001"), "kind is part of the key")
	// Pinned so a library or namespace change can't silently re-key every seeded row.
	assert.Equal(t, "4352c4d6-6325-5d84-9555-932f07a469fd", a.String())
}

func TestParse(t *testing.T) {
	id := New()
	got, err := Parse(id.String())
	require.NoError(t, err)
	assert.Equal(t, id, got)

	for _, bad := range []string{"", "p-1001", "not-a-uuid", "{" + id.String() + "}", "urn:uuid:" + id.String()} {
		_, err := Parse(bad)
		assert.Error(t, err, bad)
	}
}
