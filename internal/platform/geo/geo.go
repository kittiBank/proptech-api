// Package geo maps PostGIS geography(Point, 4326) columns to Go.
package geo

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Point is a WGS 84 position; its JSON is the FE GeoPoint.
type Point struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// Valid reports whether p is on the globe.
func (p Point) Valid() bool {
	return p.Lat >= -90 && p.Lat <= 90 && p.Lng >= -180 && p.Lng <= 180
}

// GormDataType is the column type.
func (Point) GormDataType() string { return "geography" }

// GormValue writes the point.
func (p Point) GormValue(context.Context, *gorm.DB) clause.Expr {
	return clause.Expr{SQL: "ST_SetSRID(ST_MakePoint(?, ?), 4326)::geography", Vars: []any{p.Lng, p.Lat}}
}

const (
	wkbPoint    = 1
	ewkbHasSRID = 0x20000000
)

// Scan reads the hex EWKB PostGIS returns.
func (p *Point) Scan(src any) error {
	var text string
	switch v := src.(type) {
	case string:
		text = v
	case []byte:
		text = string(v)
	default:
		return fmt.Errorf("geo: scan point: unexpected type %T", src)
	}
	b, err := hex.DecodeString(text)
	if err != nil {
		return fmt.Errorf("geo: scan point: %w", err)
	}
	errShape := errors.New("geo: scan point: not a point")
	if len(b) < 5 {
		return errShape
	}
	var bo binary.ByteOrder = binary.BigEndian
	if b[0] == 1 {
		bo = binary.LittleEndian
	}
	typ, rest := bo.Uint32(b[1:]), b[5:]
	if typ&ewkbHasSRID != 0 && len(rest) >= 4 {
		rest = rest[4:]
	}
	if typ&^ewkbHasSRID != wkbPoint || len(rest) != 16 {
		return errShape
	}
	p.Lng = math.Float64frombits(bo.Uint64(rest))
	p.Lat = math.Float64frombits(bo.Uint64(rest[8:]))
	return nil
}

const metresPerDegree = 111_320

// Offset is the point metres away from p towards bearing (degrees, 0 = north). Fine at city scale.
func (p Point) Offset(metres, bearing float64) Point {
	rad := bearing * math.Pi / 180
	return Point{
		Lat: p.Lat + metres*math.Cos(rad)/metresPerDegree,
		Lng: p.Lng + metres*math.Sin(rad)/(metresPerDegree*math.Cos(p.Lat*math.Pi/180)),
	}
}

// Rounded is p to 3 decimals (about 100 m), to show an area instead of an address.
func (p Point) Rounded() Point {
	return Point{Lat: math.Round(p.Lat*1000) / 1000, Lng: math.Round(p.Lng*1000) / 1000}
}
