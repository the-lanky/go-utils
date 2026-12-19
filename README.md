# go-utils

![Latest version](https://img.shields.io/github/v/tag/the-lanky/go-utils?label=version)
[![Go Reference](https://pkg.go.dev/badge/github.com/the-lanky/go-utils/v3.svg)](https://pkg.go.dev/github.com/the-lanky/go-utils/v3)

go-utils is a collection of Go helpers for building services with
[Fiber v3](https://github.com/gofiber/fiber). Use the packages you need for
configuration, service lifecycle, HTTP APIs, logging, and infrastructure clients.

Requires Go 1.27 or newer.

```sh
go get github.com/the-lanky/go-utils/v3
```

## Quick start

A complete service: configuration, logging, Postgres, Redis, a background
worker, health probes and graceful shutdown.

```go
package main

import (
	"context"
	"os"

	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/db/gopostgres"
	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/goconfig"
	"github.com/the-lanky/go-utils/v3/gologger"
	"github.com/the-lanky/go-utils/v3/goredis"
	"go.uber.org/zap"
)

type Config struct {
	App   goapp.Config                       `mapstructure:"app"`
	DB    gopostgres.GoPostgresConfiguration `mapstructure:"db"`
	Redis goredis.GoRedisConfig              `mapstructure:"redis"`
}

func main() {
	cfg := goconfig.MustLoad[Config]() // config.yaml, .env, then APP_PORT, DB_URL, REDIS_URL...
	prod := cfg.App.Env == "production"
	logger := gologger.New(gologger.SetServiceName(cfg.App.Name), gologger.SetIsProduction(prod))
	defer logger.Sync()

	ctx := context.Background()
	pg, err := gopostgres.Open(ctx, prod, cfg.DB, logger)
	if err != nil {
		logger.Fatal("postgres", zap.Error(err))
	}
	rdb, err := goredis.Open(ctx, cfg.Redis, logger)
	if err != nil {
		logger.Fatal("redis", zap.Error(err))
	}

	app := goapp.New(cfg.App, logger) // recover, request ID, HTTP logs, /healthz, /readyz
	app.Register("postgres", pg)      // pinged by /readyz, closed on shutdown
	app.Register("redis", rdb)
	app.Background("emails", func(ctx context.Context) error {
		return rdb.Consume(ctx, goredis.ConsumerConfig{Stream: "emails", Group: "mailer"},
			func(ctx context.Context, m goredis.StreamMessage) error { return nil })
	})
	app.Fiber().Get("/orders", func(c fiber.Ctx) error { return c.JSON([]string{}) })

	if err := app.Run(); err != nil { // blocks until SIGTERM, then shuts down gracefully
		os.Exit(1)
	}
}
```

## Packages

| Package | Purpose |
|---|---|
| [`goconfig`](goconfig/README.md) | Load config from defaults, YAML, `.env` and env vars into a struct |
| [`goapp`](goapp/README.md) | Fiber app with default middleware, health checks, workers and graceful shutdown |
| [`gologger`](gologger/README.md) | Structured zap logging and rotating JSON files |
| [`fiber/gomiddleware`](fiber/gomiddleware/README.md) | Request ID, request/response logging, Redis rate limiting |
| [`fiber/goerror`](fiber/goerror/README.md) | App error codes mapped to HTTP status, Fiber error handler |
| [`fiber/gorequest`](fiber/gorequest/README.md) | Request binding, Ozzo validation, pagination and sort parsing |
| [`fiber/goauth`](fiber/goauth/README.md) | JWT verification and signing, typed claims, and role checks |
| [`fiber/goresponse`](fiber/goresponse/README.md) | `{message, data, meta}` JSON envelope with pagination |
| [`gohttp`](gohttp/README.md) | Outbound HTTP, JSON helpers, request ID forwarding, and retries |
| [`db/gopostgres`](db/gopostgres/README.md) | GORM Postgres with retries, health check, context transactions, named connections |
| [`db/gorepo`](db/gorepo/README.md) | Generic GORM repositories with transaction-aware CRUD and pagination |
| [`db/gomigrate`](db/gomigrate/README.md) | Embedded Postgres migrations, environment-specific seeds, and CLI commands |
| [`goredis`](goredis/README.md) | Cache, cache-aside, locks, rate limiting, idempotency, Pub/Sub, Streams |
| [`gorabbit`](gorabbit/README.md) | Topic publish/consume with optional AES encryption |
| [`goencrypt`](goencrypt/README.md) | AES encrypt/decrypt of JSON values |
| [`gominio`](gominio/README.md) | MinIO upload and download |
| [`aws/gos3`](aws/gos3/README.md) | S3 upload, download, and presigned URLs |
| [`gomail`](gomail/README.md) | SMTP with HTML templates |

## Conventions

- **Helpers, not a framework.** Every package works on its own, every default
  can be changed or turned off, and the underlying object is always reachable
  (`app.Fiber()`, `pg.Database()`, `rdb.Client()`, `client.HTTP()`).
- **Constructors.** `Open(ctx, cfg, log, ...)` returns an error. `New(...)`
  does the same work but stops the program with `log.Fatal`, for startup code.
- **Lifecycle.** Clients have `Ping(ctx) error` and a `Close` method, so
  `goapp.Register` can health-check and close them.
- **Logging.** The `*zap.Logger` argument is optional. With `nil`, a package
  builds its own logger and never replaces your global `gologger.Logger`.
- **Request IDs.** Pass `c.Context()` from Fiber handlers down to these
  packages and their logs carry the `requestId` set by `gomiddleware.RequestID`.
- **Configuration.** Config structs carry `mapstructure` tags, so
  [goconfig](goconfig/README.md) or Viper can fill them. A key's environment
  variable is its path in upper snake case: `db.sslMode` is `DB_SSL_MODE`.

Each package has an `example_test.go` with the examples from its README, so
they compile with every `go test` and appear on
[pkg.go.dev](https://pkg.go.dev/github.com/the-lanky/go-utils/v3).

[Upgrade guide](docs/UPGRADING.md) · [Development](docs/DEVELOPMENT.md) · [Roadmap](docs/ROADMAP.md)
