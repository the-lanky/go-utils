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

Try `/orders`, `/healthz`, and `/readyz` on port 8080. `app.Fiber()` is the
plain `*fiber.App`, so routes, groups and every other Fiber feature work as
usual. `app.Logger()` and `app.Config()` return what the app was built with.

`New` uses `goerror.NewErrorHandler` as the error handler and adds this
middleware, outermost first:
1. panic recovery (logged with the stack, answered as a 500)
2. `GET /healthz`, which always answers 200 `{"status":"ok"}`
3. `GET /readyz` (see below)
4. `RequestID`
5. `HttpLogger`

Health probes sit before the logger, so they aren't logged.

## Config

| Field | Key | Default | Meaning |
|---|---|---|---|
| `Name` | `name` | `app` | service name, Fiber `AppName` and logger `serviceName` |
| `Env` | `env` | `development` | `production` makes the default logger production |
| `Host` | `host` | all interfaces | listen host |
| `Port` | `port` | `8080` | listen port |
| `ShutdownTimeout` | `shutdownTimeout` | `15s` | bounds every shutdown step after the delay |
| `ShutdownDelay` | `shutdownDelay` | `0` | keep serving with `/readyz` failing before draining |
| `ReadyTimeout` | `readyTimeout` | `2s` | bounds the resource pings of one `/readyz` call |

Inside a parent struct tagged `mapstructure:"app"`, goconfig reads `APP_PORT`,
`APP_SHUTDOWN_DELAY` and so on. goapp does not need goconfig: zero values get
the defaults.

## Resources and readiness

`Register(name, r)` accepts anything with `Ping(ctx) error` and/or a `Close`
method of the form `Close()`, `Close() error` or `Close(ctx) error`. Every
client in this module fits as it is. For anything else use
`RegisterFunc(name, ping, close)`; either function may be nil.

`/readyz` pings every registered resource in parallel within `ReadyTimeout`:

```json
{"status":"ok","checks":{"postgres":"ok","redis":"ok"}}
```

A failing resource makes it answer 503 with `"status":"fail"` and that
resource marked `"fail"`. Error details go to the log, not the response.
Before `Run` and during shutdown it answers 503 with `"status":"starting"` or
`"status":"shutting down"`.

## Workers and hooks

- `Background(name, fn)` runs `fn(ctx)` in its own goroutine once `Run`
  starts. Its ctx is cancelled during shutdown, after HTTP has drained. If `fn`
  returns an error or panics before shutdown, the app shuts down and `Run`
  returns the error, so the orchestrator restarts the service. Use it for
  [Redis Streams](../goredis/README.md#streams) or
  [RabbitMQ](../gorabbit/README.md) consumers.
- `OnStart(fn)` runs before the server listens, in registration order. An
  error stops startup (a failed migration, say), and registered resources are
  still closed.
- `OnShutdown(fn)` runs after the workers stop and before resources close,
  last registered first.

```go
package example

import (
	"context"
	"log"

	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/goapp"
)

func run() {
	app := goapp.New(goapp.Config{Name: "orders"}, nil)

	var cache map[string]string
	app.RegisterFunc("cache", nil, func(context.Context) error {
		cache = nil
		return nil
	})
	app.OnStart(func(ctx context.Context) error {
		cache = map[string]string{"warm": "yes"}
		return nil
	})
	app.Fiber().Get("/cache", func(c fiber.Ctx) error { return c.JSON(cache) })
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
```

## Graceful shutdown

`Run` stops on SIGINT or SIGTERM, on `Shutdown(ctx)`, or when a `Background`
worker fails. It then:
1. makes `/readyz` answer 503 and keeps serving for `ShutdownDelay`, so the load balancer stops sending traffic
2. stops accepting connections, closes those waiting for a request and lets in-flight requests finish
3. cancels the workers' ctx and waits for them
4. runs `OnShutdown` hooks, last registered first
5. closes resources in reverse registration order
6. syncs the logger

Steps 2 to 5 share `ShutdownTimeout`. A step that overruns, even one whose
`Close` ignores ctx, is logged and reported, and the rest still run. `Run`
returns nil after a clean shutdown and an error otherwise, so `main` can exit
non-zero. `RunContext(ctx)` is `Run` without signal handling.

On Kubernetes, point the readiness probe at `/readyz` and the liveness probe
at `/healthz`. Set `ShutdownDelay` longer than the readiness probe period, and
keep `ShutdownDelay + ShutdownTimeout` below `terminationGracePeriodSeconds`
(30s by default), for example a 5s delay and a 20s timeout.

## Options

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

The [root README](../README.md#quick-start) shows a complete `main` with
[goconfig](../goconfig/README.md), [gopostgres](../db/gopostgres/README.md)
and [goredis](../goredis/README.md). It uses the `Open` constructors, which
return errors, so `main` decides how to fail.
