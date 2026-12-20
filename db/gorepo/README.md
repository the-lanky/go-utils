# gorepo

Use generic GORM repositories with transaction-aware CRUD and pagination.

`github.com/the-lanky/go-utils/v3/db/gorepo`

`gorepo.New[Model](db)` builds a repository for a GORM model struct. Every
method takes `ctx` and joins the transaction started by
`gopostgres.NewGoPostgresTransaction(db).Run(ctx, fn)`, if there is one.

```go
package orders

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/db/gorepo"
	"github.com/the-lanky/go-utils/v3/fiber/goerror"
	"github.com/the-lanky/go-utils/v3/fiber/gorequest"
	"github.com/the-lanky/go-utils/v3/fiber/goresponse"
	"gorm.io/gorm"
)

type Order struct {
	ID        uint
	Name      string
	Active    bool
	DeletedAt gorm.DeletedAt // Delete sets this instead of removing the row
}

// Embed the repository to add your own queries.
type OrderRepo struct {
	*gorepo.Repository[Order]
}

func (r OrderRepo) ByName(ctx context.Context, name string) ([]Order, error) {
	var out []Order
	err := r.DB(ctx).Where("name = ?", name).Find(&out).Error
	return out, err
}

const ErrOrderNotFound goerror.GoFiberErrorCode = 2001 // registered as 404

func routes(app *fiber.App, db *gorm.DB) {
	repo := OrderRepo{gorepo.New[Order](db)}
	res := goresponse.NewGoResponseClient()

	app.Get("/orders", func(c fiber.Ctx) error {
		page := gorequest.Page(c, gorequest.WithAllowedSort("name", "createdAt"))
		orders, total, err := repo.Paginate(c.Context(), page,
			gorepo.Where("active = ?", true),
			gorepo.OrderBy(page.Sort, map[string]string{"name": "name", "createdAt": "created_at"}),
		)
		if err != nil {
			return err
		}
		return res.Jsonify(c, fiber.StatusOK, "OK", orders,
			goresponse.Meta(page.Page, page.PerPage, total))
	})
	app.Get("/orders/:id", func(c fiber.Ctx) error {
		order, err := repo.Find(c.Context(), c.Params("id"))
		if errors.Is(err, gorepo.ErrNotFound) {
			return goerror.ComposeClientError(ErrOrderNotFound, err)
		}
		if err != nil {
			return err
		}
		return c.JSON(order)
	})
}
```

## Methods

| Method | Notes |
|---|---|
| `Find(ctx, id, scopes...)` | by primary key; `ErrNotFound` when missing |
| `First(ctx, scopes...)` | first match; `ErrNotFound` when none |
| `List(ctx, scopes...)` | all matches |
| `Paginate(ctx, page, scopes...)` | one page plus the total count before limit and offset |
| `Count(ctx, scopes...)`, `Exists(ctx, id, scopes...)` | counting |
| `Create(ctx, &m)` | insert |
| `Update(ctx, &m)` | writes non-zero fields; needs the primary key |
| `Updates(ctx, id, map)` | writes the map, including zero values |
| `Delete(ctx, id)` | soft delete when the model has `gorm.DeletedAt`, otherwise a real delete |
| `DB(ctx)` | the `*gorm.DB`, in the ctx transaction, for custom queries; see [Raw SQL and clauses](#raw-sql-and-clauses) |

`gorepo.ErrNotFound` also matches `gorm.ErrRecordNotFound` with `errors.Is`.

## Scopes

Scopes are plain `func(*gorm.DB) *gorm.DB`, so GORM scopes you already have
work too.

| Scope | Effect |
|---|---|
| `Where(query, args...)` | GORM `Where` |
| `OrderBy(page.Sort, allowed)` | maps public sort keys to columns; keys missing from `allowed` are ignored |
| `Preload(association, args...)` | GORM `Preload` |

`OrderBy` is the safe way to turn the user's `sort` parameter into SQL: only
columns from the `allowed` map reach the query.

## Raw SQL and clauses

gorepo doesn't hide GORM. Use `r.DB(ctx)` in a method on your own repository
for anything the built-in methods don't cover: `Raw`, `Exec`, `Clauses`,
`Joins` and so on. It returns the ctx transaction when there is one, so these
queries join `Run` like the built-in methods do. To use a GORM feature with
`Find`, `List` or `Paginate` instead, wrap it in a scope.

```go
package orders

import (
	"context"
	"time"

	"github.com/the-lanky/go-utils/v3/db/gorepo"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Order struct {
	ID        uint
	Name      string
	Total     int64
	CreatedAt time.Time
}

type OrderRepo struct {
	*gorepo.Repository[Order]
}

type DailyTotal struct {
	Day   time.Time
	Total int64
}

// Raw runs your SQL and Scan fills any struct.
func (r OrderRepo) DailyTotals(ctx context.Context, since time.Time) ([]DailyTotal, error) {
	var out []DailyTotal
	err := r.DB(ctx).Raw(`SELECT date_trunc('day', created_at) AS day, sum(total) AS total
		FROM orders WHERE created_at >= ? GROUP BY 1 ORDER BY 1`, since).Scan(&out).Error
	return out, err
}

// Exec runs a statement and reports the rows it changed.
func (r OrderRepo) DeleteOlderThan(ctx context.Context, before time.Time) (int64, error) {
	res := r.DB(ctx).Exec("DELETE FROM orders WHERE created_at < ?", before)
	return res.RowsAffected, res.Error
}

// Clauses adds SQL clauses, here an upsert on a unique name.
func (r OrderRepo) Upsert(ctx context.Context, o *Order) error {
	return r.DB(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "name"}},
		DoUpdates: clause.AssignmentColumns([]string{"total"}),
	}).Create(o).Error
}

// ForUpdate locks the selected rows until the transaction ends.
func ForUpdate() gorepo.Scope {
	return func(db *gorm.DB) *gorm.DB { return db.Clauses(clause.Locking{Strength: "UPDATE"}) }
}

func lockedOrder(ctx context.Context, repo OrderRepo, id uint) (Order, error) {
	return repo.Find(ctx, id, ForUpdate()) // call inside Run
}

func bigOrders(ctx context.Context, repo OrderRepo) ([]Order, error) {
	return repo.List(ctx,
		gorepo.Where("total > ?", 100),
		func(db *gorm.DB) *gorm.DB { return db.Select("id", "name", "total") },
	)
}
```

| Need | Use |
|---|---|
| Filters, joins, locks, `Select`, `Unscoped` on a normal fetch or page | a scope on `Find`, `List`, `Paginate`, ... |
| Reports, aggregates, CTEs, bulk writes, upserts | `r.DB(ctx)` in a custom method |

- Don't put `Raw` in a scope: it replaces the whole query, so `Paginate`
  would count and page the wrong SQL.
- `Raw(...).Scan` returns no error when nothing matches; check the result is
  empty. `Raw(...).Take(&row)` returns `gorm.ErrRecordNotFound` instead.
  `errors.Is(err, gorepo.ErrNotFound)` does not match that plain GORM error,
  so return `gorepo.ErrNotFound` from your method, or have callers check
  `errors.Is(err, gorm.ErrRecordNotFound)`, which matches both.
- `DB(ctx)` has no model set. `Create(&order)` takes it from the argument,
  but `Updates` with a map needs `r.DB(ctx).Model(&Order{})`.
- Pass user input through `?` placeholders, never by building the SQL string.
