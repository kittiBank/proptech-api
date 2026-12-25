// Package money converts between satang (database, services) and baht (JSON, as the FE sends and
// shows it).
package money

import "math"

const satangPerBaht = 100

// Baht is satang as baht, for a response.
func Baht(satang int64) float64 { return float64(satang) / satangPerBaht }

// Satang is baht from a request as satang, rounded to the nearest one.
func Satang(baht float64) int64 { return int64(math.Round(baht * satangPerBaht)) }
