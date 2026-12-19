# gologger

Create structured zap loggers for services and add request context to log entries.

`github.com/the-lanky/go-utils/v3/gologger`

```go
package main

import (
	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
)

func main() {
	log := gologger.New(
		gologger.SetServiceName("orders-api"),
		gologger.SetIsProduction(true),
		gologger.SetFields(map[string]any{"region": "ap-southeast-1"}),
	)
	defer log.Sync()

	log.Named("orders").Info("order created", zap.String("orderId", "42"), zap.Int("items", 3))
}
```

`New` also stores the logger in `gologger.Logger`. `NewLogger` returns one without touching the global.

**Output.** Development: coloured text on stdout, Debug level. Production: JSON on stdout, Info level. By default every entry is also written as a JSON line to `logs/app-YYYY-MM-DD.log`. A new file starts each day, a day's file is split at 10 MB (3 backups, gzip), and dated files older than 28 days are deleted. JSON lines have `@time`, `@level`, `@message`, `component`, `caller`, your fields, and `serviceName`, `isProduction` and the `SetFields` values. Options: `SetFileOutput(false)` turns the file off (stdout only, for containers), and `SetLogDir("/var/log/orders")` changes the directory.

**Components.** `log.Named("orders").Named("repo")` sets `component` to `orders.repo`. Use `gologger.Named("orders")` to start from the global logger.

**Request ID everywhere.** `gomiddleware.RequestID()` puts `requestId` in `c.Context()`. Log from a handler with `gologger.Ctx`, and pass `c.Context()` down to repositories and clients. The logs from this module's packages (Redis, Postgres queries, RabbitMQ publish, MinIO/S3) then carry the same `requestId`.

```go
package example

import (
	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
)

func showOrder(c fiber.Ctx) error {
	ctx := c.Context()
	gologger.Ctx(ctx).Info("showing order", zap.String("orderId", c.Params("id")))
	return c.SendStatus(fiber.StatusOK)
}
```

Add your own request-scoped fields with `ctx = gologger.WithFields(ctx, zap.String("tenant", t))`. Inside your own types, `gologger.FromContext(ctx, myLogger)` adds the context fields to a logger you already hold. If you prefer loose key/value pairs to typed fields, use `log.Sugar().Infow("order created", "orderId", id)`.

**HTTP log redaction.** `HttpLogger` and `goerror.NewErrorHandler` always mask these:
- headers `Authorization`, `Proxy-Authorization`, `Cookie`, `Set-Cookie` and `X-Api-Key`;
- query parameters and JSON body keys (at any depth) whose names contain `password`, `token`, `secret`, `authorization` or `apiKey`.

Request and response bodies are capped at 4096 bytes by default. Use
`RedactHeaders`, `RedactBodyKeys`, and `MaxBodyBytes` to customize the
[HTTP middleware](../fiber/gomiddleware/README.md#request-ids-and-http-logs).
