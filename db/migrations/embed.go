// Package migrations embeds the goose SQL migrations, so the binaries carry their schema.
//
// Add one with `task migrate:create -- create_listings`; never edit a migration that is merged.
package migrations

import "embed"

// FS holds every *.sql file in this folder.
//
//go:embed *.sql
var FS embed.FS
