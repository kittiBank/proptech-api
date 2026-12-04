// Package ids creates and parses the UUIDs used as primary keys (CODE_RULES §3: UUIDv7 generated in Go).
package ids

import (
	"errors"

	"github.com/google/uuid"
)

// seedNamespace scopes Seed ids; changing it re-keys every seeded row, so it is fixed forever.
var seedNamespace = uuid.MustParse("0193a1d2-7c4e-7000-8000-70726f707465")

// New returns a new UUIDv7: time-ordered, so new rows land at the end of the primary key index.
func New() uuid.UUID {
	// NewV7 only fails if the OS random source fails, which crypto/rand treats as fatal anyway.
	return uuid.Must(uuid.NewV7())
}

// Seed returns a stable UUIDv5 for a seed row, from its kind ("listing") and FE mock id ("p-1001").
// Re-running the seed gives the same ids, so it updates rows instead of duplicating them.
func Seed(kind, key string) uuid.UUID {
	return uuid.NewSHA1(seedNamespace, []byte(kind+":"+key))
}

// ErrInvalid is returned by Parse for anything that is not a canonical UUID.
var ErrInvalid = errors.New("invalid uuid")

// Parse reads a UUID in canonical form (36 chars, hyphenated) only; uuid.Parse also accepts
// braces, urn: and no hyphens, which would give one resource several valid URLs.
func Parse(s string) (uuid.UUID, error) {
	if len(s) != 36 {
		return uuid.Nil, ErrInvalid
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, ErrInvalid
	}
	return id, nil
}
