package geo

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPoint_Scan(t *testing.T) {
	// SELECT ST_SetSRID(ST_MakePoint(100.5, 13.75), 4326)::geography
	const ewkb = "0101000020E610000000000000002059400000000000802B40"
	for _, src := range []any{ewkb, []byte(ewkb)} {
		var p Point
		require.NoError(t, p.Scan(src))
		assert.Equal(t, Point{Lat: 13.75, Lng: 100.5}, p)
	}
	for _, bad := range []any{nil, 1, "zz", "01", "0102000020E6100000", ewkb[:40]} {
		var p Point
		assert.Error(t, p.Scan(bad), "%v", bad)
	}
}

func TestPoint_ValidAndOffset(t *testing.T) {
	assert.True(t, Point{Lat: 13.7, Lng: 100.5}.Valid())
	assert.False(t, Point{Lat: 100.5, Lng: 13.7}.Valid())
	n := Point{Lat: 13.7, Lng: 100.5}.Offset(1113.2, 0)
	assert.InDelta(t, 13.71, n.Lat, 1e-9)
	assert.InDelta(t, 100.5, n.Lng, 1e-9)
}
