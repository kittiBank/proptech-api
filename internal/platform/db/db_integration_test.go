//go:build integration

package db_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/db/migrations"
	"github.com/kittiBank/proptech-api/internal/platform/db"
	"github.com/kittiBank/proptech-api/internal/platform/testinfra"
)

var discard = slog.New(slog.DiscardHandler)

func open(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	g, err := db.Open(t.Context(), testinfra.DBConfig(dsn), "test", discard)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close(g) })
	return g
}

func scalar(t *testing.T, g *gorm.DB, sql string, args ...any) string {
	t.Helper()
	var out string
	require.NoError(t, g.Raw(sql, args...).Scan(&out).Error, sql)
	return out
}

func TestOpen_sessionSettings(t *testing.T) {
	g := open(t, testinfra.StartPostgres(t).DSN)

	assert.Equal(t, "UTC", scalar(t, g, "SHOW timezone"))
	assert.Equal(t, "proptech-test", scalar(t, g, "SHOW application_name"))

	sqlDB, err := g.DB()
	require.NoError(t, err)
	assert.Equal(t, 10, sqlDB.Stats().MaxOpenConnections)
}

func TestHealthCheck(t *testing.T) {
	pg := testinfra.StartPostgres(t)
	g, err := db.Open(t.Context(), testinfra.DBConfig(pg.DSN), "test", discard)
	require.NoError(t, err)

	check, err := db.HealthCheck(g)
	require.NoError(t, err)
	assert.Equal(t, "postgres", check.Name())
	assert.NoError(t, check.Check(t.Context()))

	require.NoError(t, db.Close(g))
	assert.Error(t, check.Check(t.Context()), "a closed pool is not ready")
}

func TestMigrator_upStatusDownReset(t *testing.T) {
	g := open(t, testinfra.StartPostgres(t).DSN)
	ctx := t.Context()
	m, err := db.NewMigrator(g, migrations.FS, discard)
	require.NoError(t, err)

	pending, err := m.HasPending(ctx)
	require.NoError(t, err)
	assert.True(t, pending, "fresh database")

	require.NoError(t, m.Up(ctx))
	require.NoError(t, m.Up(ctx), "up again is a no-op")

	pending, err = m.HasPending(ctx)
	require.NoError(t, err)
	assert.False(t, pending)

	st, err := m.Status(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, st)
	assert.Equal(t, "20261202090000_baseline.sql", st[0].Name)
	assert.True(t, st[0].Applied())

	// Baseline: extensions and the updated_at helper exist.
	assert.Equal(t, "2", scalar(t, g, "SELECT count(*) FROM pg_extension WHERE extname IN ('postgis','pg_trgm')"))
	assert.Equal(t, "1", scalar(t, g, "SELECT count(*) FROM pg_proc WHERE proname = 'set_updated_at'"))

	require.NoError(t, m.Reset(ctx))
	assert.Equal(t, "0", scalar(t, g, "SELECT count(*) FROM pg_proc WHERE proname = 'set_updated_at'"))

	require.NoError(t, m.Up(ctx), "migrations replay cleanly after a reset")
	require.NoError(t, m.Down(ctx))
	pending, err = m.HasPending(ctx)
	require.NoError(t, err)
	assert.True(t, pending)
}

func TestMigrator_concurrentUpIsSerialised(t *testing.T) {
	dsn := testinfra.StartPostgres(t).DSN
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range errs {
		g := open(t, dsn)
		m, err := db.NewMigrator(g, migrations.FS, discard)
		require.NoError(t, err)
		wg.Go(func() { errs[i] = m.Up(t.Context()) })
	}
	wg.Wait()
	for _, err := range errs {
		assert.NoError(t, err, "the advisory lock makes the others wait, then find nothing to do")
	}
}

type item struct {
	ID        int64
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// itemsTable creates a table wired like module tables will be (updated_at trigger).
func itemsTable(t *testing.T, g *gorm.DB) {
	t.Helper()
	require.NoError(t, g.Exec(`
		CREATE TABLE items (
			id         bigint PRIMARY KEY,
			name       text NOT NULL UNIQUE,
			created_at timestamptz NOT NULL DEFAULT now(),
			updated_at timestamptz NOT NULL DEFAULT now()
		);
		CREATE TRIGGER items_set_updated_at BEFORE UPDATE ON items FOR EACH ROW EXECUTE FUNCTION set_updated_at();
	`).Error)
}

func count(t *testing.T, g *gorm.DB) int64 {
	t.Helper()
	var n int64
	require.NoError(t, g.Model(&item{}).Count(&n).Error)
	return n
}

func TestTxManager(t *testing.T) {
	g := testinfra.StartDB(t)
	itemsTable(t, g)
	tx := db.NewTxManager(g)
	ctx := t.Context()
	insert := func(ctx context.Context, id int64) error {
		return db.Conn(ctx, g).Create(&item{ID: id, Name: "n" + string(rune('a'+id))}).Error
	}

	t.Run("commit", func(t *testing.T) {
		require.NoError(t, tx.Do(ctx, func(ctx context.Context) error {
			assert.True(t, db.InTx(ctx))
			return insert(ctx, 1)
		}))
		assert.Equal(t, int64(1), count(t, g))
	})

	t.Run("error rolls back", func(t *testing.T) {
		boom := errors.New("boom")
		err := tx.Do(ctx, func(ctx context.Context) error {
			require.NoError(t, insert(ctx, 2))
			return boom
		})
		assert.ErrorIs(t, err, boom)
		assert.Equal(t, int64(1), count(t, g))
	})

	t.Run("panic rolls back and re-panics", func(t *testing.T) {
		assert.Panics(t, func() {
			_ = tx.Do(ctx, func(ctx context.Context) error {
				require.NoError(t, insert(ctx, 3))
				panic("bug")
			})
		})
		assert.Equal(t, int64(1), count(t, g))
	})

	t.Run("nested Do joins the outer transaction", func(t *testing.T) {
		boom := errors.New("outer fails after inner succeeded")
		err := tx.Do(ctx, func(ctx context.Context) error {
			require.NoError(t, tx.Do(ctx, func(ctx context.Context) error { return insert(ctx, 4) }))
			return boom
		})
		assert.ErrorIs(t, err, boom)
		assert.Equal(t, int64(1), count(t, g), "inner insert rolled back with the outer")
	})

	t.Run("unique violation is translated", func(t *testing.T) {
		err := db.Conn(ctx, g).Create(&item{ID: 99, Name: "nb"}).Error
		assert.ErrorIs(t, err, gorm.ErrDuplicatedKey)
	})
}

func TestSetUpdatedAt(t *testing.T) {
	g := testinfra.StartDB(t)
	itemsTable(t, g)
	ctx := t.Context()
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, g.Exec("INSERT INTO items (id, name, created_at, updated_at) VALUES (1, 'a', ?, ?)", old, old).Error)

	// Raw update that forgets updated_at: the trigger bumps it.
	require.NoError(t, db.Conn(ctx, g).Exec("UPDATE items SET name = 'b' WHERE id = 1").Error)
	var got item
	require.NoError(t, g.First(&got, 1).Error)
	assert.True(t, got.UpdatedAt.After(old), "bumped, got %s", got.UpdatedAt)

	// The app sets updated_at from its own clock: the trigger keeps it.
	appTime := time.Date(2030, 5, 5, 5, 5, 5, 123456000, time.UTC)
	require.NoError(t, g.Model(&item{ID: 1}).Updates(map[string]any{"name": "c", "updated_at": appTime}).Error)
	require.NoError(t, g.First(&got, 1).Error)
	assert.True(t, appTime.Equal(got.UpdatedAt), "kept, got %s", got.UpdatedAt)
	assert.True(t, old.Equal(got.CreatedAt))
}
