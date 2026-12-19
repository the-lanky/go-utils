# goapp

Set up a Fiber v3 service with health probes, background workers, and graceful shutdown.

`github.com/the-lanky/go-utils/v3/goapp`

## Quick start

```go
package main

import (
	"log"

	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/goapp"
)

func main() {
	app := goapp.New(goapp.Config{Name: "orders", Port: 8080}, nil)
	app.Fiber().Get("/orders", func(c fiber.Ctx) error {
		return c.JSON([]string{})
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
```

Try `/orders`, `/healthz`, and `/readyz` on port 8080.

`New` builds a Fiber app. It uses `goerror.NewErrorHandler` as the error handler and adds this middleware, outermost first:
1. panic recovery (logged with the stack, answered as a 500)
2. `GET /healthz`, which always answers 200
3. `GET /readyz`, which pings every registered resource in parallel within `ReadyTimeout` and answers 503 listing the failing ones. Error details go to the log, not the response.
4. `RequestID`
5. `HttpLogger`

Health probes sit before the logger, so they aren't logged.

`Config` fields (all optional): `Name`, `Env`, `Host`, `Port` (8080), `ShutdownTimeout` (15s), `ShutdownDelay` (0) and `ReadyTimeout` (2s). It carries `mapstructure` and `default` tags for goconfig, but goapp doesn't need goconfig.

**Resources.** `Register(name, r)` accepts anything with `Ping(ctx) error` and/or a `Close` method of the form `Close()`, `Close() error` or `Close(ctx) error`. That covers the gopostgres and goredis clients as they are. For other shapes, use `RegisterFunc(name, ping, close)`.

**Graceful shutdown.** `Run` stops on SIGINT or SIGTERM, on `Shutdown(ctx)`, or when a `Background` worker fails or panics. It then:
1. makes `/readyz` answer 503 and keeps serving for `ShutdownDelay`, so the load balancer stops sending traffic
2. stops accepting connections, closes those waiting for a request and lets in-flight requests finish
3. cancels the workers' ctx and waits for them
4. runs `OnShutdown` hooks, last registered first
5. closes resources in reverse registration order
6. syncs the logger

Steps 2 to 5 share `ShutdownTimeout`. A step that overruns, even one whose `Close` ignores ctx, is logged and reported, and the rest still run. `Run` returns nil after a clean shutdown and an error otherwise, so `main` can exit non-zero. An `OnStart` error (a failed migration, say) stops startup, and registered resources are still closed. `RunContext(ctx)` is `Run` without signal handling.

**Changing the defaults.**

| Option | Effect |
|---|---|
| `WithFiberConfig(fiber.Config{...})` | start from your Fiber config; goapp only fills `AppName` and `ErrorHandler` when empty |
| `WithErrorHandler(h)` | your own error handler |
| `WithoutDefaultMiddleware()`, `WithoutRecover()`, `WithoutRequestID()`, `WithoutHTTPLogger()` | turn default middleware off |
| `WithMiddleware(handlers...)` | add middleware after the defaults |
| `WithCORS(cors.Config{...})` | add Fiber's CORS middleware |
| `WithHTTPLogOptions(gologger.RedactHeaders(...))` | redaction for HTTP and error logs |
| `WithHealthPaths("/live", "/ready")` | rename the probes; `""` turns one off |
| `WithSignals(...)` | signals that start shutdown |
| `WithListener(ln)` | serve on your own `net.Listener` |

## Wiring a service

Load configuration with [goconfig](../goconfig/README.md) and register resources such as [PostgreSQL](../db/gopostgres/README.md) and [Redis](../goredis/README.md) for readiness checks and shutdown.

```go
package main

import (
	"log"

	"github.com/the-lanky/go-utils/v3/db/gopostgres"
	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/goconfig"
	"github.com/the-lanky/go-utils/v3/gologger"
	"github.com/the-lanky/go-utils/v3/goredis"
)

type Config struct {
	App   goapp.Config                       `mapstructure:"app"`
	DB    gopostgres.GoPostgresConfiguration `mapstructure:"db"`
	Redis goredis.GoRedisConfig              `mapstructure:"redis"`
}

func main() {
	cfg := goconfig.MustLoad[Config]()
	prod := cfg.App.Env == "production"
	logger := gologger.New(gologger.SetServiceName(cfg.App.Name), gologger.SetIsProduction(prod))
	app := goapp.New(cfg.App, logger)

	app.Register("postgres", gopostgres.New(prod, cfg.DB, logger))
	app.Register("redis", goredis.New(cfg.Redis, logger, false))

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
```

Set `DB_URL` and `REDIS_URL` to your connection URLs before running the
example. You can also set `db.url` and `redis.url` in `config.yaml`.

Use `app.OnStart` for startup work and `app.OnShutdown` for cleanup hooks.
Use `app.Background` for workers that accept a context, such as a
[Redis Streams consumer](../goredis/README.md) or a
[RabbitMQ consumer](../gorabbit/README.md). The worker context is cancelled
during shutdown.
