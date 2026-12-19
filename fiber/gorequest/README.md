# gorequest

Bind and validate Fiber requests, and parse pagination and sorting parameters.

`github.com/the-lanky/go-utils/v3/fiber/gorequest`

## Binding and validation

`Bind[T]` fills `T` from the body, then the query, then the route params,
using Fiber's binders and the `json`, `query` and `uri` tags. When several
sources set the same field, the later one wins. If `T` (or `*T`) implements
Ozzo's `ValidateWithContext` or `Validate`, the result is validated, with
`ValidateWithContext` preferred.

```go
package example

import (
	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/go-ozzo/ozzo-validation/v4/is"
	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/fiber/goerror"
	"github.com/the-lanky/go-utils/v3/fiber/gorequest"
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

// Ozzo calls Validate on each element of Items, so no validation.Each is
// needed. Rules other than Required skip zero values: qty 0 passes Min(1).
func (in *createOrder) Validate() error {
	return validation.ValidateStruct(in,
		validation.Field(&in.Email, validation.Required, is.Email),
		validation.Field(&in.Items, validation.Required),
	)
}

func newApp() *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(nil)})
	app.Post("/orders", func(c fiber.Ctx) error {
		order, err := gorequest.Bind[createOrder](c)
		if err != nil {
			return err // 400 for a parse error, 422 for a validation error
		}
		return c.Status(fiber.StatusCreated).JSON(order)
	})
	return app
}
```

With `goerror.NewErrorHandler` (or goapp), a body that can't be parsed
returns HTTP 400 (`goerror.BAD_REQUEST`) and a failed validation returns HTTP
422 (`goerror.VALIDATION_ERROR`). Field errors use the JSON names and mirror
nested objects and arrays; valid array elements are `null` so indexes line up.
Posting `{"email":"a@example.com","items":[{"qty":1},{"qty":-1}]}` answers:

```json
{"message":"Validation failed","data":{"items":[null,{"qty":"must be no less than 1"}]},"code":422,"type":"Unprocessable Entity"}
```

A validator that returns one request-wide error (not field errors) puts its
message in `data`.

> **Note:** Ozzo rules other than `Required` skip zero values, so `0`, `""`
> and `false` pass `Min(1)` or `is.Email`. Add `validation.Required` when a
> zero value is not allowed.

## Pagination and sorting

```go
app.Get("/orders", func(c fiber.Ctx) error {
	page := gorequest.Page(c, gorequest.WithAllowedSort("createdAt", "name"))
	// page.Offset, page.PerPage and page.Sort go to your query, for example
	// gorepo.Paginate, and page.Page and page.PerPage to goresponse.CreateMeta.
	return c.JSON(page)
})
```

`GET /orders?page=3&perPage=500&sort=-createdAt,secret,name` gives:

```json
{"Page":3,"PerPage":100,"Offset":200,"Sort":[{"Field":"createdAt","Desc":true},{"Field":"name","Desc":false}]}
```

- `page` defaults to 1 and `perPage` to 10, capped at 100. Invalid or
  non-positive values use the defaults.
- `sort` is a comma-separated list; a leading `-` means descending. Each
  entry becomes a `SortField{Field, Desc}`.
- `WithAllowedSort(fields...)` drops unlisted fields, and an empty allowlist
  turns sorting off. Always use an allowlist before turning sort fields into
  SQL; [gorepo.OrderBy](../../db/gorepo/README.md) also maps them to columns.

| Option | Effect |
|---|---|
| `WithAllowedSort(fields...)` | sortable fields |
| `WithDefaultPerPage(n)` | page size when `perPage` is missing (default 10) |
| `WithMaxPerPage(n)` | page size cap (default 100); `0` turns the cap off |
