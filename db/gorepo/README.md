# gorepo

Use generic GORM repositories with transaction-aware CRUD and pagination.

`github.com/the-lanky/go-utils/v3/db/gorepo`

`gorepo.New[Model](db)` builds a repository for a GORM model struct. It provides
`Find`, `First`, `List`, `Paginate`, `Create`, `Update`, `Updates`, `Delete`,
`Exists`, and `Count`. Methods join the transaction carried by
`gopostgres.NewGoPostgresTransaction(db).Run(ctx, fn)`. Embed the repository to
add model-specific methods and use `repo.DB(ctx)` for custom GORM queries.

```go
package orders

import (
	"context"

	"github.com/the-lanky/go-utils/v3/db/gorepo"
	"github.com/the-lanky/go-utils/v3/fiber/gorequest"
	"gorm.io/gorm"
)

type Order struct {
	ID     uint
	Name   string
	Active bool
}

func listActive(ctx context.Context, db *gorm.DB, page gorequest.PageQuery) ([]Order, int64, error) {
	repo := gorepo.New[Order](db)
	return repo.Paginate(ctx, page,
		gorepo.Where("active = ?", true),
		gorepo.OrderBy(page.Sort, map[string]string{"name": "name"}),
	)
}
```

`Paginate` returns the total before applying the page limit and offset. Use
`OrderBy` to map public sort keys to database columns. Missing rows match both
`gorepo.ErrNotFound` and `gorm.ErrRecordNotFound` with `errors.Is`. `Update`
writes nonzero fields and requires the model's primary key. Use `Updates` with
a map to write zero values.
