package money

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBahtSatang(t *testing.T) {
	for baht, satang := range map[float64]int64{0: 0, 38500000: 3850000000, 1234.56: 123456, 0.29: 29} {
		assert.Equal(t, satang, Satang(baht))
		assert.InDelta(t, baht, Baht(satang), 0)
	}
	b, err := json.Marshal(Baht(3850000000))
	require.NoError(t, err)
	assert.Equal(t, "38500000", string(b), "whole baht, no exponent")
}
