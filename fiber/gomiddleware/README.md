# gomiddleware

Add request IDs, structured HTTP logs, and rate limits to Fiber routes.

`github.com/the-lanky/go-utils/v3/fiber/gomiddleware`

## Request IDs and HTTP logs

```go
package example

import (
	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/fiber/goerror"
	"github.com/the-lanky/go-utils/v3/fiber/gomiddleware"
	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
)

func newApp(log *zap.Logger) *fiber.App {
	opts := []gologger.HTTPOption{
		gologger.RedactHeaders("X-Session"),
		gologger.MaxBodyBytes(1024),
	}
	app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(log, opts...)})
	app.Use(gomiddleware.RequestID(), gomiddleware.HttpLogger(log, opts...))
	return app
}
```

Register `RequestID` before `HttpLogger` so the logs include the request ID.
`RequestID` uses the incoming `X-Request-ID` header or generates an ID. It
sets the response header and puts the ID in `c.Context()` so you can pass it
through to downstream logs with [gologger](../../gologger/README.md).
[goapp](../../goapp/README.md) installs both middleware by default.

## Rate limiting

Mount `RateLimit` on the routes you want to limit. The example accepts a
[goredis](../../goredis/README.md) client or another implementation of
`gomiddleware.RateLimiter`.

```go
package example

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/fiber/gomiddleware"
)

func registerLogin(app *fiber.App, limiter gomiddleware.RateLimiter, login fiber.Handler) {
	auth := app.Group("/auth", gomiddleware.RateLimit(limiter, gomiddleware.RateLimitConfig{
		Name: "auth", Limit: 5, Window: time.Minute,
	}))
	auth.Post("/login", login)
}
```

The default key is the client's IP. Use `KeyFunc` to choose a different key
or `Skip` to bypass selected requests. The middleware sets
`X-RateLimit-Limit` and `X-RateLimit-Remaining`, and adds `Retry-After` when
returning HTTP 429. Requests proceed if the limiter returns an error. Set
`FailClosed` to return HTTP 503 on limiter errors.
