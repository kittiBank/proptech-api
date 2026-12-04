package fixtures

import (
	"encoding/json"
	"io/fs"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every exported fixture is valid, non-empty JSON, and FE ids are unique per list.
func TestFixtures(t *testing.T) {
	files, err := fs.Glob(FS, "*.json")
	require.NoError(t, err)
	require.NotEmpty(t, files)

	for _, f := range files {
		t.Run(f, func(t *testing.T) {
			b, err := fs.ReadFile(FS, f)
			require.NoError(t, err)
			var v any
			require.NoError(t, json.Unmarshal(b, &v))
			assert.NotEmpty(t, v)

			items, ok := v.([]any)
			if !ok {
				return
			}
			seen := map[string]bool{}
			for _, it := range items {
				obj, ok := it.(map[string]any)
				if !ok {
					continue
				}
				key, _ := obj["id"].(string)
				if key == "" {
					key, _ = obj["slug"].(string)
				}
				if key == "" {
					continue
				}
				assert.False(t, seen[key], "duplicate id %q", key)
				seen[key] = true
			}
		})
	}
}
