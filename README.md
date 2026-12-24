<div align="center">

<img src="docs/assets/logo.svg" alt="go-utils" height="96">

<h3>Helpers for Fiber v3 services</h3>

<p>Config, lifecycle, HTTP, data and messaging helpers that stay out of your way.</p>

[![Latest version](https://img.shields.io/github/v/tag/the-lanky/go-utils?label=version&color=00ADD8)](https://github.com/the-lanky/go-utils/tags)
[![Go Reference](https://pkg.go.dev/badge/github.com/the-lanky/go-utils/v3.svg)](https://pkg.go.dev/github.com/the-lanky/go-utils/v3)
[![Go version](https://img.shields.io/badge/go-1.27%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/dl/)
[![Go Report Card](https://goreportcard.com/badge/github.com/the-lanky/go-utils/v3)](https://goreportcard.com/report/github.com/the-lanky/go-utils/v3)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

[Quick start](#quick-start) · [Packages](#packages) · [Documentation](#documentation) · [Roadmap](docs/ROADMAP.md)

</div>

---

## Why go-utils

- **Helpers, not a framework.** Use one package or all of them. Every default
  can be changed or turned off, and the underlying object (`*fiber.App`,
  `*gorm.DB`, the Redis client, `*http.Client`) is always one call away.
- **A service in about 30 lines.** Config, logging, databases, probes and
  shutdown are wired for you; `main` only adds routes.
- **Production behaviour by default.** `/healthz` and `/readyz`, graceful
  SIGTERM draining, panic recovery and redacted request logs.
- **Request IDs end to end.** One `requestId` flows from the incoming request
  through Postgres, Redis, RabbitMQ, S3 and outbound HTTP logs.
- **Configuration from the environment.** Typed structs filled from defaults,
  YAML, `.env` and environment variables, with every missing field reported at once.
- **Examples that compile.** Every README example also lives in an
  `example_test.go`, so `go test` catches docs that drift from the API.

## Install

```sh
go get github.com/the-lanky/go-utils/v3
```

Requires Go 1.27 or newer.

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

What you get from those lines:

- `GET /healthz` for liveness and `GET /readyz`, which pings Postgres and Redis
- graceful shutdown on SIGTERM: readiness fails, in-flight requests drain,
  the worker stops, then connections close
- structured JSON logs in production, each with the request's `requestId`
- consistent JSON error responses and panic recovery

## Packages

Each package has its own guide. Pick only the ones you need.

### Bootstrap

| Package | What it does |
|---|---|
| [`goconfig`](goconfig/README.md) | Load config from defaults, YAML, `.env` and env vars into a typed struct |
| [`goapp`](goapp/README.md) | Fiber app with default middleware, health probes, workers and graceful shutdown |
| [`gologger`](gologger/README.md) | Structured zap logging with request context and rotating JSON files |
| [`gootel`](gootel/README.md) | OpenTelemetry traces and metrics for Fiber, gohttp, GORM, Redis and RabbitMQ, with the trace ID in logs |

### HTTP

| Package | What it does |
|---|---|
| [`fiber/gomiddleware`](fiber/gomiddleware/README.md) | Request IDs, redacted request/response logs, Redis rate limiting |
| [`fiber/goerror`](fiber/goerror/README.md) | Application error codes mapped to HTTP status, Fiber error handler |
| [`fiber/gorequest`](fiber/gorequest/README.md) | Request binding, Ozzo validation, pagination and sort parsing |
| [`fiber/goauth`](fiber/goauth/README.md) | JWT verification and signing, typed claims and role checks |
| [`fiber/goresponse`](fiber/goresponse/README.md) | `{message, data, meta}` JSON envelope with pagination |
| [`gohttp`](gohttp/README.md) | Outbound HTTP with JSON helpers, retries and request ID forwarding |

### Data

| Package | What it does |
|---|---|
| [`db/gopostgres`](db/gopostgres/README.md) | GORM Postgres with retries, health check, context transactions, named connections |
| [`db/gorepo`](db/gorepo/README.md) | Generic repositories with transaction-aware CRUD and pagination |
| [`db/gomigrate`](db/gomigrate/README.md) | Embedded Postgres migrations, per-environment seeds and CLI commands |
| [`goredis`](goredis/README.md) | Cache, cache-aside, locks, rate limiting, idempotency, Pub/Sub and Streams |

### Messaging and storage

| Package | What it does |
|---|---|
| [`gorabbit`](gorabbit/README.md) | RabbitMQ topics with manual ack, dead-lettering, concurrency, reconnect and hooks |
| [`gominio`](gominio/README.md) | MinIO upload, download and streaming; a `gostorage.Bucket` |
| [`aws/gos3`](aws/gos3/README.md) | S3 upload, download and presigned URLs; a `gostorage.Bucket` |
| [`gostorage`](gostorage/README.md) | One object storage interface for MinIO and S3: put, get, stat, delete, list, presign |
| [`gomail`](gomail/README.md) | SMTP with HTML templates |
| [`goencrypt`](goencrypt/README.md) | AES encrypt/decrypt of JSON values, with opt-in AES-GCM |

## Conventions

<details>
<summary>How every package in this module behaves</summary>

<br>

- **Constructors.** `Open(ctx, cfg, log, ...)` returns an error. `New(...)`
  does the same work but stops the program with `log.Fatal`, for startup code.
- **Lifecycle.** Clients have `Ping(ctx) error` and a `Close` method, so
  `goapp.Register` can health-check and close them.
- **Logging.** The `*zap.Logger` argument is optional. With `nil`, a package
  builds its own logger and never replaces your global `gologger.Logger`.
  `gologger.SetFallback(...)` configures those loggers, for example
  `SetFileOutput(false)` to keep them on stdout (see
  [gologger](gologger/README.md#fallback-loggers)).
- **Request IDs.** Pass `c.Context()` from Fiber handlers down to these
  packages and their logs carry the `requestId` set by `gomiddleware.RequestID`.
- **Configuration.** Config structs carry `mapstructure` tags, so
  [goconfig](goconfig/README.md) or Viper can fill them. A key's environment
  variable is its path in upper snake case: `db.sslMode` is `DB_SSL_MODE`.
- **Escape hatches.** `app.Fiber()`, `pg.Database()`, `rdb.Client()` and
  `client.HTTP()` return the underlying objects.

</details>

## Documentation

| | |
|---|---|
| [API reference](https://pkg.go.dev/github.com/the-lanky/go-utils/v3) | Every exported symbol, with runnable examples |
| [Upgrade guide](docs/UPGRADING.md) | Moving from v1 or v2, and the deprecated v3 APIs |
| [Development](docs/DEVELOPMENT.md) | Checks before committing and integration tests |
| [Roadmap](docs/ROADMAP.md) | Planned work, decisions and open questions |

## License

go-utils is released under the [MIT License](LICENSE).
