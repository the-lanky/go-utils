package gopostgres

import (
	"context"
	"database/sql"
	"errors"
	"sync"

	"gorm.io/gorm"
)

// GoPostgresTransactionInterface runs functions inside a database transaction.
// The transaction is committed when the function returns nil and rolled back
// when it returns an error or panics (the panic is then re-raised).
type GoPostgresTransactionInterface interface {
	// WithTransaction passes the transaction to fn as a *gorm.DB.
	WithTransaction(ctx context.Context, fn func(tx *gorm.DB) error, opts ...*sql.TxOptions) error
	// Run carries the transaction in the ctx given to fn; repositories get it
	// with Conn(ctx, db).
	Run(ctx context.Context, fn func(ctx context.Context) error, opts ...*sql.TxOptions) error
}

// trx runs transactions on one database.
type trx struct {
	db *gorm.DB
}

var errNoDatabase = errors.New("gopostgres: transaction has no database, call NewGoPostgresTransaction or Register first")

// txKey identifies the transaction a ctx carries for one connection pool, so
// several databases can each have their own transaction in the same ctx.
type txKey struct{ pool *sql.DB }

// WithTransaction runs fn in a transaction. If ctx already carries a
// transaction on this database (from Run), fn runs in a savepoint inside it
// and opts are ignored.
func (t *trx) WithTransaction(ctx context.Context, fn func(tx *gorm.DB) error, opts ...*sql.TxOptions) error {
	if t == nil || t.db == nil {
		return errNoDatabase
	}
	return Conn(ctx, t.db).Transaction(fn, opts...)
}

// Run runs fn in a transaction and gives it a ctx that carries the
// transaction. If ctx already carries a transaction on this database, fn runs
// in a savepoint inside it: an error rolls back only fn's work, and opts are
// ignored.
func (t *trx) Run(ctx context.Context, fn func(ctx context.Context) error, opts ...*sql.TxOptions) error {
	if t == nil || t.db == nil {
		return errNoDatabase
	}
	pool, err := t.db.DB()
	if err != nil {
		return err
	}
	key := txKey{pool}

	base := t.db
	if tx, ok := ctx.Value(key).(*gorm.DB); ok {
		base = tx
	}
	return base.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(context.WithValue(ctx, key, tx))
	}, opts...)
}

// Conn returns the transaction ctx carries for db (see Run), or db itself,
// both bound to ctx. Repositories call it so they work the same inside and
// outside a transaction:
//
//	func (r *repo) Create(ctx context.Context, o *Order) error {
//		return gopostgres.Conn(ctx, r.db).Create(o).Error
//	}
func Conn(ctx context.Context, db *gorm.DB) *gorm.DB {
	if pool, err := db.DB(); err == nil {
		if tx, ok := ctx.Value(txKey{pool}).(*gorm.DB); ok {
			return tx.WithContext(ctx)
		}
	}
	return db.WithContext(ctx)
}

// GoPostgresTransaction is the default transaction helper, returned by
// GoTransaction(""). It is set by NewGoPostgresTransaction.
//
// Deprecated: keep the value NewGoPostgresTransaction returns instead.
var GoPostgresTransaction = &trx{}

var (
	trxMu                  sync.RWMutex
	mGoPostgresTransaction map[string]*trx = make(map[string]*trx)
)

// NewGoPostgresTransaction returns a new transaction helper for db and makes
// it the default one returned by GoTransaction("").
// Each call returns its own instance, so helpers returned earlier keep
// using the database they were created with.
func NewGoPostgresTransaction(db *gorm.DB) GoPostgresTransactionInterface {
	t := &trx{db: db}
	trxMu.Lock()
	GoPostgresTransaction = t
	trxMu.Unlock()
	return t
}

// SetupPostgreTransaction sets up a transaction helper for each named database.
//
// Deprecated: use Register.
func SetupPostgreTransaction(connections map[string]*gorm.DB) {
	trxMu.Lock()
	defer trxMu.Unlock()
	for connection, db := range connections {
		mGoPostgresTransaction[connection] = &trx{db: db}
	}
}

// GetPostgreTransaction returns the transaction helper for a named database.
//
// Deprecated: use Transaction.
func GetPostgreTransaction(connectionName string) (*trx, error) {
	return lookupTransaction(connectionName)
}

// GoTransaction returns the default helper for "" or the named one, and nil
// when the name is unknown.
//
// Deprecated: use Transaction, which returns an error instead of nil.
func GoTransaction(connectionName string) GoPostgresTransactionInterface {
	if len(connectionName) == 0 {
		trxMu.RLock()
		defer trxMu.RUnlock()
		return GoPostgresTransaction
	}
	if t, err := lookupTransaction(connectionName); err == nil {
		return t
	}
	return nil
}
