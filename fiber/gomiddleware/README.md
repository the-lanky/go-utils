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

- `RequestID` uses the incoming `X-Request-ID` header (`gomiddleware.XRequestID`)
  or generates an ID. It sets the response header and puts the ID in
  `c.Context()`, so pass `c.Context()` down and
  [gologger](../../gologger/README.md#request-context) adds it to every log.
- `HttpLogger` logs `http request` and `http response` entries with the
  method, path, status, timing and the redacted headers and bodies. Pass the
  same options to `goerror.NewErrorHandler` so error logs are redacted alike.

[goapp](../../goapp/README.md) installs both by default.

## Rate limiting

Mount `RateLimit` on the routes you want to limit. A
[goredis](../../goredis/README.md) client satisfies `gomiddleware.RateLimiter`;
so does anything else with the same `Allow` method.

```go
package example

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/fiber/gomiddleware"
	"github.com/the-lanky/go-utils/v3/goredis"
)

func registerLogin(app *fiber.App, rdb goredis.GoRedis, login fiber.Handler) {
	auth := app.Group("/auth", gomiddleware.RateLimit(rdb, gomiddleware.RateLimitConfig{
		Name: "auth", Limit: 5, Window: time.Minute,
	}))
	auth.Post("/login", login)
}
```

| Field | Default | Meaning |
|---|---|---|
| `Limit`, `Window` | required | allowed requests per sliding window |
| `Name` | `http` | separates this limit's counters from other limits |
| `KeyFunc` | client IP | who is limited |
| `Skip` | none | return true to bypass the limit for a request |
| `FailClosed` | `false` | answer 503 when the limiter errors; by default requests go through and the error is logged |
| `Log` | a new gologger logger | logger for limiter errors |

Responses on limited routes carry `X-RateLimit-Limit` and `X-RateLimit-Remaining`. A
limited request gets HTTP 429 with `Retry-After`.

To limit per user, mount the limiter after `goauth.JWT` and key on the subject:

```go
cfg := gomiddleware.RateLimitConfig{
	Name: "api", Limit: 100, Window: time.Minute,
	KeyFunc: func(c fiber.Ctx) string {
		if claims, ok := goauth.Claims[jwt.MapClaims](c); ok {
			if sub, _ := claims.GetSubject(); sub != "" {
				return "user:" + sub
			}
		}
		return "ip:" + c.IP()
	},
}
```
