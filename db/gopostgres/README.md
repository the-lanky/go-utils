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

func connect(ctx context.Context) (gopostgres.GoPostgres, error) {
	return gopostgres.Open(ctx, false, gopostgres.GoPostgresConfiguration{
		URL: "postgres://orders:secret@localhost:5432/orders", ApplicationName: "orders-api",
		ConnectTimeout: 5 * time.Second, Retries: 5, RetryInterval: 3 * time.Second,
	}, nil)
}
```

`Open(ctx, isProduction, cfg, log, opts...)` connects, retrying as
configured, and returns an error. `New(isProduction, cfg, log)` does the same
but stops the program when it can't connect. Retries stop when `ctx` is
cancelled.

- `pg.Database()` is the `*gorm.DB` and `pg.SQL()` the `*sql.DB` pool.
- `pg.Ping(ctx)` is for readiness checks and `pg.Close()` for shutdown;
  register the client with [goapp](../../goapp/README.md) to get both.
- `WithGormConfig(&gorm.Config{...})` passes GORM settings.

## Config

| Field | Key | Default |
|---|---|---|
| `URL` | `url` | none; when set (a `postgres://` URL or `key=value` string) it replaces the fields below |
| `Host`, `Port` | `host`, `port` | `port` 5432 |
| `User`, `Password`, `Database` | `user`, `password`, `database` | none |
| `SSLMode` | `sslMode` | `disable` |
| `ApplicationName` | `applicationName` | none |
| `SearchPath` | `searchPath` | server default (`"$user", public`); see [Schemas](#schemas) |
| `ConnectTimeout` | `connectTimeout` | driver default |
| `MaximumIdleConnection` | `maximumIdleConnection` | 10 |
| `MaximumOpenConnection` | `maximumOpenConnection` | 100 |
| `ConnectionMaxLifeTime` | `connectionMaxLifeTime` | 1h |
| `ConnectionMaxIdleTime` | `connectionMaxIdleTime` | no limit |
| `SlowSqlThreshold` | `slowSqlThreshold` | 2s |
| `EnableQueryLogging` | `enableQueryLogging` | `false` |
| `Retries` | `retries` | 1 attempt |
| `RetryInterval` | `retryInterval` | 5s |

Under a parent key `db`, goconfig reads `DB_URL`, `DB_SSL_MODE` and so on.
Field values are escaped, so passwords may contain any character.

SQL logs go through the zap logger with `source=gorm` and `sql`, `rows` and
`elapsed` fields: every query when `EnableQueryLogging` is on, otherwise only
slow queries and errors (Warn level in production). "Record not found" is not
logged.

## Transactions

Keep the transaction in `context`, so repositories take only `ctx` and work
the same inside and outside a transaction:

```go
package example

import (
	"context"
	"database/sql"

	"github.com/the-lanky/go-utils/v3/db/gopostgres"
	"gorm.io/gorm"
)

type Order struct {
	ID uint
}

type OrderRepo struct{ db *gorm.DB }

// Create joins the transaction in ctx, if there is one.
func (r *OrderRepo) Create(ctx context.Context, o *Order) error {
	return gopostgres.Conn(ctx, r.db).Create(o).Error
}

func createOrder(ctx context.Context, db *gorm.DB, reserveStock func(context.Context) error) error {
	orders := &OrderRepo{db: db}
	tr := gopostgres.NewGoPostgresTransaction(db)
	return tr.Run(ctx, func(ctx context.Context) error {
		if err := orders.Create(ctx, &Order{}); err != nil {
			return err // rolls back
		}
		return reserveStock(ctx)
	}, &sql.TxOptions{Isolation: sql.LevelSerializable})
}
```

- A `Run` called with a ctx that already carries a transaction on the same
  database runs in a savepoint: its error rolls back only its own work.
- A panic rolls back and is re-raised.
- The optional last argument, `*sql.TxOptions`, sets isolation or read-only
  for the outer transaction.
- `WithTransaction(ctx, func(tx *gorm.DB) error {...})` passes `tx`
  explicitly, if you prefer.
- [gorepo](../gorepo/README.md) repositories join the ctx transaction on their own.

## Several databases

```go
gopostgres.Register("reporting", reporting.Database())

db, err := gopostgres.Connection("reporting")   // *gorm.DB
tr, err := gopostgres.Transaction("reporting")  // transaction helper
```

An unknown name returns `gopostgres.ErrConnectionNotFound`. Transactions in
ctx are kept per database, so `Conn(ctx, reportingDB)` never returns the
orders database's transaction.

## Schemas

`SearchPath` sets the schema search path for every connection in the pool,
in the same syntax as `SET search_path`. Tables without a schema in their
name are read and created in the first schema listed. To use a fixed set of
schemas in one database, open one pool per schema and register each:

```go
package example

import (
	"context"

	"github.com/the-lanky/go-utils/v3/db/gopostgres"
)

func connectSchemas(ctx context.Context, base gopostgres.GoPostgresConfiguration) error {
	for _, schema := range []string{"billing", "reporting"} {
		cfg := base
		cfg.SearchPath = schema + ", public" // public for shared tables and extensions
		cfg.MaximumOpenConnection = 10      // each schema has its own pool
		pg, err := gopostgres.Open(ctx, false, cfg, nil)
		if err != nil {
			return err
		}
		gopostgres.Register(schema, pg.Database())
	}
	return nil
}
```

- The schema must exist: Postgres skips a missing schema in the search path,
  and then creates tables in the next schema listed.
- A `search_path` already in `URL` wins over `SearchPath`.
- Names with capitals or special characters need double quotes, as in SQL:
  `SearchPath: "\"Billing\""`.
- [gomigrate](../gomigrate/README.md) given `pg.SQL()` uses the same search
  path, so its migrations and version table land in that schema.
- Each pool is separate, so a transaction can't span two schemas. When it
  must, use one pool and write the schema in the table names instead
  (`billing.invoices`), or with GORM's `NamingStrategy.TablePrefix` through
  `WithGormConfig`.

## Deprecated

`SetupPostgreConnection`, `SetupPostgreTransaction`, `GetPostgreConnection`,
`GetPostgreTransaction`, `GoTransaction` and the `GoPostgresConnection` and
`GoPostgresTransaction` globals still work. Use `Register`, `Connection`,
`Transaction` and `NewGoPostgresTransaction` instead.
