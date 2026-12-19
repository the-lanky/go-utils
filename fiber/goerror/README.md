# goerror

Map application errors to HTTP statuses and return a consistent JSON error
response from Fiber.

`github.com/the-lanky/go-utils/v3/fiber/goerror`

```go
package example

import (
	"errors"

	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/fiber/goerror"
)

const ErrUserNotFound goerror.GoFiberErrorCode = 1001

func newApp() *fiber.App {
	goerror.RegisterGoFiberError(
		map[goerror.GoFiberErrorCode]*goerror.GoFiberErrorCommon{
			ErrUserNotFound: {ClientMessage: "User not found"},
		},
		map[goerror.GoFiberErrorCode]int{
			ErrUserNotFound: fiber.StatusNotFound,
		},
	)

	app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(nil)})
	app.Get("/users/:id", func(c fiber.Ctx) error {
		// Replace this error with the detail returned by your user lookup.
		return goerror.ComposeClientError(ErrUserNotFound, errors.New("no matching user"))
	})
	return app
}
```

Register custom codes at startup. Error responses contain `message`, `data`,
`code`, and `type`. The underlying error and its trace go to the log.
The same HTTP mapping applies when errors are wrapped with `%w`.

- A `GoFiberErrorCommon` uses the status registered for its code.
- A `*fiber.Error`, such as an unknown route or `fiber.ErrUnauthorized`, keeps
  Fiber's status and message and returns code `0`.
- Other errors return HTTP 500 with `UNKNOWN_ERROR`.

[goapp](../../goapp/README.md) installs this handler by default.
[gorequest](../gorequest/README.md) uses it to return binding and validation
errors.
