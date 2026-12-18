package gopostgres

import (
	"errors"
	"fmt"
	"sync"

	"gorm.io/gorm"
)

// ErrConnectionNotFound is returned when no database is registered under a name.
var ErrConnectionNotFound = errors.New("gopostgres: connection not found")

// GoPostgresConnection holds the connections registered by name.
//
// Deprecated: use Register and Connection; reading the map directly skips
// the lock.
var GoPostgresConnection map[string]*gorm.DB = make(map[string]*gorm.DB)

var connectionsMu sync.RWMutex

// Register stores db under name, for Connection(name) and Transaction(name).
func Register(name string, db *gorm.DB) {
	connectionsMu.Lock()
	GoPostgresConnection[name] = db
	connectionsMu.Unlock()

	trxMu.Lock()
	mGoPostgresTransaction[name] = &trx{db: db}
	trxMu.Unlock()
}

// Connection returns the database registered under name.
func Connection(name string) (*gorm.DB, error) {
	connectionsMu.RLock()
	db, ok := GoPostgresConnection[name]
	connectionsMu.RUnlock()
	if ok {
		return db, nil
	}

	trxMu.RLock()
	t, ok := mGoPostgresTransaction[name]
	trxMu.RUnlock()
	if ok {
		return t.db, nil
	}
	return nil, fmt.Errorf("%w: %q", ErrConnectionNotFound, name)
}

// Transaction returns the transaction helper for the database registered
// under name.
func Transaction(name string) (GoPostgresTransactionInterface, error) {
	t, err := lookupTransaction(name)
	if err != nil {
		return nil, err
	}
	return t, nil
}

func lookupTransaction(name string) (*trx, error) {
	trxMu.RLock()
	t, ok := mGoPostgresTransaction[name]
	trxMu.RUnlock()
	if ok {
		return t, nil
	}

	connectionsMu.RLock()
	db, ok := GoPostgresConnection[name]
	connectionsMu.RUnlock()
	if ok {
		return &trx{db: db}, nil
	}
	return nil, fmt.Errorf("%w: %q", ErrConnectionNotFound, name)
}

// SetupPostgreConnection stores db under connectionName.
//
// Deprecated: use Register, which also sets up the transaction helper.
func SetupPostgreConnection(connectionName string, db *gorm.DB) {
	connectionsMu.Lock()
	defer connectionsMu.Unlock()
	GoPostgresConnection[connectionName] = db
}

// GetPostgreConnection returns the database stored under connectionName.
//
// Deprecated: use Connection.
func GetPostgreConnection(connectionName string) (*gorm.DB, error) {
	return Connection(connectionName)
}
