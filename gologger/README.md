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
	log := gologger.New( // also sets gologger.Logger
		gologger.SetServiceName("orders-api"),
		gologger.SetIsProduction(true),
		gologger.SetFileOutput(false), // stdout only, for containers
		gologger.SetFields(map[string]any{"region": "ap-southeast-1"}),
	)
	defer log.Sync()

	log.Named("orders").Info("order created", zap.String("orderId", "42"), zap.Int("items", 3))
}
```

`New` builds a logger and stores it in the global `gologger.Logger`.
`NewLogger` builds the same logger without touching the global.

## Options

| Option | Default | Effect |
|---|---|---|
| `SetServiceName(name)` | empty | adds `serviceName` to every entry |
| `SetIsProduction(on)` | `false` | production: JSON on stdout at Info level; development: coloured text at Debug level |
| `SetFields(map)` | none | adds fixed fields to every entry |
| `SetFileOutput(on)` | `true` | also write JSON lines to daily files |
| `SetLogDir(dir)` | `logs` | directory for the daily files |

The daily file is `logs/app-YYYY-MM-DD.log`. A day's file is split at 10 MB
(3 backups, gzip), and dated files older than 28 days are deleted. In
containers, turn files off with `SetFileOutput(false)` and let the platform
collect stdout.

JSON lines have `@time`, `@level`, `@message`, `component`, `caller`, your
fields, plus `serviceName`, `isProduction` and the `SetFields` values.
Error-level entries and above include a `stacktrace`.

**Components.** `log.Named("orders").Named("repo")` sets `component` to
`orders.repo`. `gologger.Named("orders")` starts from the global logger.

## Fallback loggers

The packages in this module take an optional `*zap.Logger`. When you pass
`nil`, they build their own with `gologger.Fallback`, and they never replace
the global `gologger.Logger`. By default, a fallback logger uses the `NewLogger`
defaults (coloured text at Debug level, plus the daily file) with
`serviceName` set to the package name, such as `GoRedis`. goapp and
gopostgres also take production mode from their config.

To change every fallback at once, call `SetFallback` in `main` before
opening clients. Its options are applied last, so they win:

```go
package main

import "github.com/the-lanky/go-utils/v3/gologger"

func main() {
	// Stdout only, JSON, and one service name for every package's logs.
	gologger.SetFallback(
		gologger.SetFileOutput(false),
		gologger.SetIsProduction(true),
		gologger.SetServiceName("orders-api"),
	)
	// ... open clients with a nil logger
}
```

Calling `SetFallback` again replaces the earlier options, and calling it
with no options restores the defaults. A logger that was already built keeps
its settings. To pass one logger to every package instead, give them your own
`*zap.Logger`.

## Request context

`gomiddleware.RequestID()` puts `requestId` in `c.Context()`. Pass
`c.Context()` down to repositories and clients, and the logs from this
module's packages (Redis, Postgres queries, RabbitMQ, MinIO/S3, outbound HTTP)
carry the same `requestId`.

```go
package example

import (
	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
)

func showOrder(c fiber.Ctx) error {
	// Ctx uses the global logger set by gologger.New.
	gologger.Ctx(c.Context()).Info("showing order", zap.String("orderId", c.Params("id")))
	return c.SendStatus(fiber.StatusOK)
}
```

> **Note:** `gologger.Ctx(ctx)` and `gologger.FromContext(ctx, nil)` use the
> global logger. If you built your logger with `NewLogger` and never called
> `New`, the global is unset and these calls log **nothing**. Pass your logger
> explicitly with `gologger.FromContext(ctx, myLogger)`.

```go
package example

import (
	"context"

	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
)

func logWithContext() {
	base := gologger.NewLogger(gologger.SetServiceName("orders-api"), gologger.SetFileOutput(false))

	ctx := gologger.WithRequestID(context.Background(), "req-123")
	ctx = gologger.WithFields(ctx, zap.String("tenant", "acme"))

	gologger.FromContext(ctx, base).Info("order created") // has requestId and tenant
}
```

| Function | Use |
|---|---|
| `WithFields(ctx, fields...)` | add request-scoped fields, for example a tenant |
| `WithRequestID(ctx, id)` / `RequestID(ctx)` | set or read the request ID outside Fiber, for example in a queue consumer |
| `FromContext(ctx, log)` | `log` with the context fields added |
| `Ctx(ctx)` | the global logger with the context fields added |

For loose key/value pairs instead of typed fields, use
`log.Sugar().Infow("order created", "orderId", id)`.

## HTTP log redaction

`HttpLogger`, `goerror.NewErrorHandler` and gohttp always mask:
- headers `Authorization`, `Proxy-Authorization`, `Cookie`, `Set-Cookie` and `X-Api-Key`;
- query parameters and JSON body keys (at any depth) whose names contain
  `password`, `token`, `secret`, `authorization` or `apiKey`.

Request and response bodies are capped at 4096 bytes. `RedactHeaders`,
`RedactBodyKeys` and `MaxBodyBytes` extend these rules for the
[HTTP middleware](../fiber/gomiddleware/README.md#request-ids-and-http-logs).
`RedactURL(u, opts...)` applies the same query rules to a URL you log
yourself:

```go
u, _ := url.Parse("https://api.example.com/orders?page=2&token=s3cr3t&sig=abc")
gologger.RedactURL(u, gologger.RedactBodyKeys("sig"))
// https://api.example.com/orders?page=2&sig=%5BREDACTED%5D&token=%5BREDACTED%5D
```
