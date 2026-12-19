# go-utils

![Latest version](https://img.shields.io/github/v/tag/the-lanky/go-utils?label=version)
[![Go Reference](https://pkg.go.dev/badge/github.com/the-lanky/go-utils/v3.svg)](https://pkg.go.dev/github.com/the-lanky/go-utils/v3)

go-utils is a collection of Go helpers for building services with
[Fiber v3](https://github.com/gofiber/fiber). Use the packages you need for
configuration, service lifecycle, HTTP APIs, logging, and infrastructure clients.

Requires Go 1.27 or newer. Start with [goapp](goapp/README.md) to set up a
Fiber service, or install any package listed below by its import path.

```sh
go get github.com/the-lanky/go-utils/v3/goapp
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

[Upgrade guide](docs/UPGRADING.md) · [Development](docs/DEVELOPMENT.md) · [Roadmap](docs/ROADMAP.md)
