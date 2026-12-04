package seed

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kittiBank/proptech-api/internal/platform/config"
)

// fakeTx runs fn directly and records whether it was used.
type fakeTx struct{ calls int }

func (f *fakeTx) Do(ctx context.Context, fn func(context.Context) error) error {
	f.calls++
	return fn(ctx)
}

var fx = NewFixtures(fstest.MapFS{
	"listings.json": {Data: []byte(`[{"id":"p-1001","title":"A","extra":true},{"id":"p-1002","title":"B"}]`)},
	"broken.json":   {Data: []byte(`[{"id":`)},
})

func recorder(order *[]string, name string, err error) Seeder {
	return Seeder{Name: name, Run: func(context.Context, Fixtures) error {
		*order = append(*order, name)
		return err
	}}
}

func newRunner(tx Transactor, seeders ...Seeder) *Runner {
	return NewRunner(tx, fx, slog.New(slog.DiscardHandler), seeders...)
}

func TestFixtures_Load(t *testing.T) {
	var rows []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	require.NoError(t, fx.Load("listings", &rows), "unknown FE fields are ignored")
	assert.Len(t, rows, 2)
	assert.Equal(t, "p-1001", rows[0].ID)

	assert.ErrorContains(t, fx.Load("nope", &rows), "nope.json")
	assert.ErrorContains(t, fx.Load("broken", &rows), "broken.json")
	assert.Error(t, fx.Load("../secrets", &rows), "names are plain file names")
}

func TestRunner_runsAllInOrderInOneTransaction(t *testing.T) {
	var order []string
	tx := &fakeTx{}
	r := newRunner(tx, recorder(&order, "identity", nil), recorder(&order, "catalog", nil))

	require.NoError(t, r.Run(t.Context(), config.EnvLocal, nil))
	assert.Equal(t, []string{"identity", "catalog"}, order, "registration order (dependencies first)")
	assert.Equal(t, 1, tx.calls)
}

func TestRunner_only(t *testing.T) {
	var order []string
	r := newRunner(&fakeTx{}, recorder(&order, "identity", nil), recorder(&order, "catalog", nil), recorder(&order, "content", nil))

	require.NoError(t, r.Run(t.Context(), config.EnvStaging, []string{"content", "identity"}))
	assert.Equal(t, []string{"identity", "content"}, order, "still registration order")

	err := r.Run(t.Context(), config.EnvLocal, []string{"catalogue"})
	assert.ErrorContains(t, err, `unknown seeder "catalogue"`)
}

func TestRunner_refusesProduction(t *testing.T) {
	var order []string
	tx := &fakeTx{}
	err := newRunner(tx, recorder(&order, "identity", nil)).Run(t.Context(), config.EnvProduction, nil)
	assert.ErrorIs(t, err, ErrProduction)
	assert.Empty(t, order)
	assert.Zero(t, tx.calls)
}

func TestRunner_stopsAtFirstError(t *testing.T) {
	var order []string
	boom := errors.New("boom")
	r := newRunner(&fakeTx{}, recorder(&order, "identity", boom), recorder(&order, "catalog", nil))

	err := r.Run(t.Context(), config.EnvLocal, nil)
	assert.ErrorIs(t, err, boom)
	assert.ErrorContains(t, err, "seed identity")
	assert.Equal(t, []string{"identity"}, order)
}

func TestNewRunner_rejectsBadRegistrations(t *testing.T) {
	noop := func(context.Context, Fixtures) error { return nil }
	assert.Panics(t, func() { newRunner(&fakeTx{}, Seeder{Name: "a", Run: noop}, Seeder{Name: "a", Run: noop}) }, "duplicate")
	assert.Panics(t, func() { newRunner(&fakeTx{}, Seeder{Name: "", Run: noop}) }, "no name")
	assert.Panics(t, func() { newRunner(&fakeTx{}, Seeder{Name: "a"}) }, "no func")
}

func TestRunner_noSeeders(t *testing.T) {
	assert.NoError(t, newRunner(&fakeTx{}).Run(t.Context(), config.EnvLocal, nil))
}
