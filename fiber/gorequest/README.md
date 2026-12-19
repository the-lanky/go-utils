# gorequest

Bind and validate Fiber requests, and parse pagination and sorting parameters.

`github.com/the-lanky/go-utils/v3/fiber/gorequest`

`Bind[T]` uses Fiber’s body, query, and route binders in that order. Use
`json`, `query`, and `uri` tags for the corresponding sources. When multiple
sources set the same field, the later source takes precedence. Ozzo validation
runs after binding and prefers `ValidateWithContext` over `Validate` when the
request type implements both.

```go
package example

import (
	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/go-ozzo/ozzo-validation/v4/is"
	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/fiber/goerror"
	"github.com/the-lanky/go-utils/v3/fiber/gorequest"
	"github.com/the-lanky/go-utils/v3/fiber/goresponse"
)

type orderItem struct {
	Quantity int `json:"qty"`
}

func (i orderItem) Validate() error {
	return validation.ValidateStruct(&i,
		validation.Field(&i.Quantity, validation.Min(1)),
	)
}

type createOrder struct {
	Email string      `json:"email"`
	Items []orderItem `json:"items"`
}

func (in *createOrder) Validate() error {
	return validation.ValidateStruct(in,
		validation.Field(&in.Email, validation.Required, is.Email),
		validation.Field(&in.Items, validation.Required, validation.Each()),
	)
}

func newApp() *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(nil)})
	res := goresponse.NewGoResponseClient()

	app.Post("/orders", func(c fiber.Ctx) error {
		order, err := gorequest.Bind[createOrder](c)
		if err != nil {
			return err
		}
		return c.Status(fiber.StatusCreated).JSON(order)
	})
	app.Get("/orders", func(c fiber.Ctx) error {
		page := gorequest.Page(c, gorequest.WithAllowedSort("createdAt", "name"))
		// Pass page.Offset, page.PerPage and page.Sort to your list query.
		orders, total := []createOrder{}, 0
		return res.Jsonify(c, fiber.StatusOK, "OK", orders,
			res.CreateMeta(page.Page, page.PerPage, total))
	})
	return app
}
```

With `goerror.NewErrorHandler` or `goapp`, parse failures return HTTP 400
(`goerror.BAD_REQUEST`) and validation failures return HTTP 422
(`goerror.VALIDATION_ERROR`). Field errors use JSON names and mirror nested
objects and arrays. For example, if only the second item has an invalid
quantity, `data` contains `{"items":[null,{"qty":"must be no less than 1"}]}`.
For a validator that returns a single request-wide error, `data` contains its
message.

`Page` defaults to page 1 with 10 rows and caps `perPage` at 100. Invalid or
nonpositive values use the defaults. A sort such as `-createdAt,name` requests
descending `createdAt` followed by ascending `name`.
`WithAllowedSort` drops unlisted fields and an empty allowlist disables sorting.
Use an allowlist before mapping sort fields to database columns.
`WithDefaultPerPage` and `WithMaxPerPage` configure the page size and cap.
`WithMaxPerPage(0)` disables the cap.
