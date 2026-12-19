# gopostgres

Open PostgreSQL connections with GORM and share transactions across repositories.

`github.com/the-lanky/go-utils/v3/db/gopostgres`

```go
package example

import (
	"context"
	"time"

	"github.com/the-lanky/go-utils/v3/db/gopostgres"
)

func connect(ctx context.Context, databaseURL string) (gopostgres.GoPostgres, error) {
	return gopostgres.Open(ctx, false, gopostgres.GoPostgresConfiguration{
		URL: databaseURL, ApplicationName: "orders-api",
		ConnectTimeout: 5 * time.Second, Retries: 5, RetryInterval: 3 * time.Second,
	}, nil)
}
```

`Open` returns an error; `New(isProduction, config, log)` does the same but stops the program when it can't connect. `URL`, when set (a `postgres://` URL or a `key=value` string), is used instead of the individual fields. Field values are escaped, so passwords may contain any character. Retries wait `RetryInterval` between attempts and stop when `ctx` is cancelled. Pass GORM settings with `gopostgres.WithGormConfig(&gorm.Config{...})`.

Use `pg.Ping(ctx)` in readiness checks and call `pg.Close()` during shutdown, or register the client with [goapp](../../goapp/README.md). Use `pg.Database()` for GORM and `pg.SQL()` for the underlying connection pool.

Defaults: 10 idle and 100 open connections, 1 h connection lifetime, no idle timeout, 2 s slow-query threshold, `sslmode=disable`. SQL logs go through the zap logger with `source=gorm` and `sql`, `rows` and `elapsed` fields: every query when `EnableQueryLogging` is on, otherwise only slow queries and errors. "Record not found" is not logged.

#### Transactions

Keep the transaction in `context`, so repositories take only `ctx` and work the same inside and outside a transaction:

```go
package example

import (
	"context"

	"github.com/the-lanky/go-utils/v3/db/gopostgres"
	"gorm.io/gorm"
)

type Order struct {
	ID uint
}

type OrderRepo struct{ db *gorm.DB }

func (r *OrderRepo) Create(ctx context.Context, o *Order) error {
	return gopostgres.Conn(ctx, r.db).Create(o).Error
}

func createOrder(ctx context.Context, db *gorm.DB, order *Order, reserveStock func(context.Context) error) error {
	orders := &OrderRepo{db: db}
	tr := gopostgres.NewGoPostgresTransaction(db)
	return tr.Run(ctx, func(ctx context.Context) error {
		if err := orders.Create(ctx, order); err != nil {
			return err
		}
		return reserveStock(ctx)
	})
}
```

A `Run` (or `WithTransaction`) called with a ctx that already carries a transaction on the same database runs in a savepoint: its error rolls back only its own work. A panic rolls back and is re-raised. Pass `&sql.TxOptions{Isolation: sql.LevelSerializable}` or `ReadOnly: true` as the last argument to set isolation or read-only (outer transaction only).

`WithTransaction(ctx, func(tx *gorm.DB) error {...})` is still there if you prefer passing `tx` explicitly.

#### Several databases

```go
package example

import (
	"github.com/the-lanky/go-utils/v3/db/gopostgres"
	"gorm.io/gorm"
)

func registerReporting(pg gopostgres.GoPostgres) {
	gopostgres.Register("reporting", pg.Database())
}

func reportingDB() (*gorm.DB, error) {
	return gopostgres.Connection("reporting")
}
```

Use `gopostgres.Transaction("reporting")` to get the transaction helper for that connection. An unknown name returns `gopostgres.ErrConnectionNotFound`.

Transactions in ctx are kept per database, so `Conn(ctx, reportingDB)` never returns the orders database's transaction. The older `SetupPostgreConnection`, `SetupPostgreTransaction`, `GetPostgre*` and `GoTransaction` still work but are deprecated.
