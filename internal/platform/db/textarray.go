package db

import (
	"database/sql/driver"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
)

// TextArray is a text[] column. A nil array is written as {} (our array columns are NOT NULL).
type TextArray []string

// GormDataType is the column type.
func (TextArray) GormDataType() string { return "text[]" }

var arrayEscape = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

// Value writes the Postgres array literal, every item quoted.
func (a TextArray) Value() (driver.Value, error) {
	items := make([]string, len(a))
	for i, s := range a {
		items[i] = `"` + arrayEscape.Replace(s) + `"`
	}
	return "{" + strings.Join(items, ",") + "}", nil
}

// Scan reads a text[] column.
func (a *TextArray) Scan(src any) error {
	var out []string
	if err := pgtype.NewMap().SQLScanner(&out).Scan(src); err != nil {
		return fmt.Errorf("scan text[]: %w", err)
	}
	*a = out
	return nil
}
