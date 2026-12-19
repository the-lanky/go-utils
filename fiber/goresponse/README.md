# goresponse

Send JSON responses from Fiber with a consistent envelope and optional
pagination metadata.

`github.com/the-lanky/go-utils/v3/fiber/goresponse`

```go
package example

import (
	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/fiber/gorequest"
	"github.com/the-lanky/go-utils/v3/fiber/goresponse"
)

func registerOrders(app *fiber.App) {
	res := goresponse.NewGoResponseClient()
	app.Get("/orders", func(c fiber.Ctx) error {
		page := gorequest.Page(c)
		// Replace these with the current page of results and the full count.
		orders, total := []string{"A-1", "A-2"}, int64(12)
		meta := goresponse.Meta(page.Page, page.PerPage, total)
		return res.Jsonify(c, fiber.StatusOK, "OK", orders, meta)
	})
}
```

`GET /orders?page=2&perPage=10` answers:

```json
{"message":"OK","data":["A-1","A-2"],"meta":{"page":2,"perPage":10,"total":12,"totalPage":2}}
```

- `Jsonify(c, status, message, data, meta)` sets the status and writes the
  envelope. Pass `nil` as `meta` to leave it out.
- `goresponse.Meta(page, perPage, total)` fills `page`, `perPage`, `total`
  and `totalPage` from the page number, page size and the total number of
  matching rows. `total` is an `int64`, so the count from `gorepo.Paginate` or
  GORM's `Count` passes straight in. `totalPage` is at least 1.
- `res.CreateMeta(page, perPage, total)` does the same with an `int` total.

Use [gorequest](../gorequest/README.md) to parse pagination parameters,
[gorepo](../../db/gorepo/README.md) to query a page, and
[goerror](../goerror/README.md) for error responses, which use the same
`message` and `data` fields.
