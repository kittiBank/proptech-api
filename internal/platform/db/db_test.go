package db

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/kittiBank/proptech-api/internal/platform/config"
)

// dryRun returns a *gorm.DB that builds SQL but never connects.
func dryRun(t *testing.T) *gorm.DB {
	t.Helper()
	g, err := gorm.Open(postgres.New(postgres.Config{DSN: "postgres://u:p@127.0.0.1:1/db"}),
		&gorm.Config{DryRun: true, DisableAutomaticPing: true})
	require.NoError(t, err)
	return g
}

func TestOpen_unreachableDoesNotLeakPassword(t *testing.T) {
	cfg := config.DB{
		URL:             "postgres://u:s3cret-pass@127.0.0.1:1/db?connect_timeout=1",
		MaxOpenConns:    2,
		MaxIdleConns:    1,
		ConnMaxLifetime: time.Minute,
		ConnMaxIdleTime: time.Minute,
		SlowQuery:       time.Second,
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	_, err := Open(ctx, cfg, "test", slog.New(slog.DiscardHandler))
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "s3cret-pass")
}

func TestOpen_badURL(t *testing.T) {
	_, err := Open(t.Context(), config.DB{URL: "postgres://u:s3cret@[::1"}, "test", slog.New(slog.DiscardHandler))
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "s3cret")
}

func TestConn_withoutTxUsesBaseBoundToCtx(t *testing.T) {
	base := dryRun(t)
	type key struct{}
	ctx := context.WithValue(t.Context(), key{}, "v")

	got := Conn(ctx, base)
	assert.Same(t, base.ConnPool, got.ConnPool)
	assert.Equal(t, "v", got.Statement.Context.Value(key{}))
}

func TestConn_insideTxUsesTx(t *testing.T) {
	base, tx := dryRun(t), dryRun(t)
	ctx := withTx(t.Context(), tx)

	got := Conn(ctx, base)
	assert.Same(t, tx.ConnPool, got.ConnPool)
	assert.NotSame(t, base.ConnPool, got.ConnPool)
}

func TestTxManager_nestedDoJoinsOuterTx(t *testing.T) {
	// The manager's own DB is never touched: a nested Do runs fn in the transaction already in ctx.
	m := NewTxManager(nil)
	outer := dryRun(t)
	ctx := withTx(t.Context(), outer)

	var inner *gorm.DB
	err := m.Do(ctx, func(ctx context.Context) error {
		inner = Conn(ctx, nil)
		return nil
	})
	require.NoError(t, err)
	assert.Same(t, outer.ConnPool, inner.ConnPool)

	boom := errors.New("boom")
	assert.ErrorIs(t, m.Do(ctx, func(context.Context) error { return boom }), boom)
}

func TestInTx(t *testing.T) {
	assert.False(t, InTx(t.Context()))
	assert.True(t, InTx(withTx(t.Context(), dryRun(t))))
}
