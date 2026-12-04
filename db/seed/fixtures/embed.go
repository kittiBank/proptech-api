// Package fixtures embeds the JSON seed fixtures exported from the proptech-web mocks.
//
// Regenerate with `task seed:export` (never edit the JSON by hand); seeders read them through
// seed.Fixtures.
package fixtures

import "embed"

// FS holds every *.json file in this folder.
//
//go:embed *.json
var FS embed.FS
