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

// Codes 0, 400 and 422 are built in; pick other numbers for your own.
const ErrUserNotFound goerror.GoFiberErrorCode = 1001

func newApp() *fiber.App {
	// Call once at startup with every custom code.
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
		// The wrapped error goes to the log, not to the client.
		return goerror.ComposeClientError(ErrUserNotFound, errors.New("no row for id 7"))
	})
	return app
}
```

`GET /users/7` answers:

```
HTTP/1.1 404 Not Found

{"message":"User not found","data":null,"code":1001,"type":"Not Found"}
```

## Codes

| Code | Constant | HTTP status | Message |
|---|---|---|---|
| 0 | `UNKNOWN_ERROR` | 500 | An unknown error occurred |
| 400 | `BAD_REQUEST` | 400 | Bad request |
| 422 | `VALIDATION_ERROR` | 422 | Validation failed |

`RegisterGoFiberError(messages, statuses)` sets your own codes.

> **Note:** each call **replaces** the previous custom codes, so register all
> of them in one call at startup. The built-in codes above always stay
> available; don't reuse their numbers.

## How errors are answered

The error handler picks the response from the error, also when it is wrapped
with `%w`:
- A `*GoFiberErrorCommon` (from `ComposeClientError`) uses the status
  registered for its code.
- A `*fiber.Error`, such as an unknown route or `fiber.ErrUnauthorized`, keeps
  Fiber's status and message and returns code `0`.
- Any other error returns HTTP 500 with `UNKNOWN_ERROR`.

The response always has `message`, `data`, `code` and `type` (the status
text). The underlying error and its trace go to the log, with the same
[redaction](../../gologger/README.md#http-log-redaction) as the HTTP logs.

To change one response, adjust the error before returning it:
`SetClientMessage(msg)` replaces `message` and `SetServerMessage(v)` fills
`data`, as [gorequest](../gorequest/README.md) does with field errors.

[goapp](../../goapp/README.md) installs this handler by default.
