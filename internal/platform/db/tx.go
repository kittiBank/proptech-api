package db

import (
	"context"

	"gorm.io/gorm"
)

type txKey struct{}

// TxManager runs a function in a database transaction. Services own transactions (CODE_RULES §3):
// they call Do, and repositories pick the transaction up from ctx with Conn.
type TxManager struct {
	db *gorm.DB
}

// NewTxManager returns a TxManager for g.
func NewTxManager(g *gorm.DB) *TxManager {
	return &TxManager{db: g}
}

// Do runs fn in a transaction: commit if fn returns nil, roll back if it returns an error or panics
// (the panic is re-raised). A Do inside another Do joins the outer transaction, so a service
// method can call another one and the whole unit commits or rolls back together.
func (m *TxManager) Do(ctx context.Context, fn func(ctx context.Context) error) error {
	if InTx(ctx) {
		return fn(ctx)
	}
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(withTx(ctx, tx))
	})
}

// Conn returns the transaction in ctx, or base when there is none, bound to ctx.
// Repositories use it for every query: `db.Conn(ctx, r.db).Where(…)`.
func Conn(ctx context.Context, base *gorm.DB) *gorm.DB {
	if tx, ok := ctx.Value(txKey{}).(*gorm.DB); ok {
		return tx.WithContext(ctx)
	}
	return base.WithContext(ctx)
}

// InTx reports whether ctx carries a transaction started by TxManager.Do.
func InTx(ctx context.Context) bool {
	_, ok := ctx.Value(txKey{}).(*gorm.DB)
	return ok
}

func withTx(ctx context.Context, tx *gorm.DB) context.Context {
	return context.WithValue(ctx, txKey{}, tx)
}
