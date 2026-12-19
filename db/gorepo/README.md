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
			res.CreateMeta(page.Page, page.PerPage, int(total)))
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
| `DB(ctx)` | the `*gorm.DB` for this model, in the ctx transaction, for custom queries |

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
