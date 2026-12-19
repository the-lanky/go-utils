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
		// Replace these values with the current page of results and the full count.
		orders, total := []string{}, 0
		meta := res.CreateMeta(page.Page, page.PerPage, total)
		return res.Jsonify(c, fiber.StatusOK, "OK", orders, meta)
	})
}
```

`Jsonify` sets the status and returns `message` and `data`. Pass `nil` to
omit `meta`. `CreateMeta` fills `page`, `perPage`, `total`, and
`totalPage` from the page number, page size, and total matching rows. Use
[gorequest](../gorequest/README.md) to parse pagination parameters and
[goerror](../goerror/README.md) to format errors.
