package db

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTextArray(t *testing.T) {
	for _, want := range []TextArray{{}, {"pool", "gym"}, {`a,b`, `say "hi"`, `back\slash`, "", "NULL", "{x}", "เลี้ยงสัตว์ได้"}} {
		v, err := want.Value()
		require.NoError(t, err)
		var got TextArray
		require.NoError(t, got.Scan(v))
		assert.ElementsMatch(t, want, got, v)
	}
	v, err := TextArray(nil).Value()
	require.NoError(t, err)
	assert.Equal(t, "{}", v)
}
