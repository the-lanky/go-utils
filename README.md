# Go Utils Functions

![GitHub tag (latest by date)](https://img.shields.io/github/v/tag/the-lanky/go-utils?label=version)

[![Go Reference](https://pkg.go.dev/badge/github.com/the-lanky/go-utils/v3.svg)](https://pkg.go.dev/github.com/the-lanky/go-utils/v3)

Helpers for Go services built on [Fiber v3](https://github.com/gofiber/fiber): logging, HTTP middleware, error and response formats, and clients for Postgres, Redis, RabbitMQ, MinIO, S3 and SMTP.

```sh
go get github.com/the-lanky/go-utils/v3
```

```go
import "github.com/the-lanky/go-utils/v3/gologger"
```

Requires Go 1.27 or newer.

## Upgrading from v2

v3 replaces logrus with [zap](https://github.com/uber-go/zap). Change imports from `.../go-utils/v2/...` to `.../go-utils/v3/...`, then check these changes:

- **Logger type**: every constructor, `gologger.New`/`NewLogger`, `gologger.Logger` and `RateLimitConfig.Log` use `*zap.Logger` instead of `*logrus.Logger`. In tests, pass `zap.NewNop()` instead of a logrus logger writing to `io.Discard`.
- **Structured messages**: package logs are short messages with typed fields (`stream`, `key`, `queue`, `error`, …) plus a `component` field (`GoRedis`, `GoRabbit`, …), instead of `[GoRedis] ...` text. Update any log searches or alerts that match the old text.
- **HTTP logs**: `HttpLogger` and the error handler log `http request`, `http response` or `http error` with the record in an `http` field, instead of one JSON string in `@message`. Sensitive headers, query parameters and JSON body keys are now masked and bodies are cut to 4 KB (see [gologger](#gologger)).
- **Production stdout is JSON**: with `SetIsProduction(true)` stdout gets JSON lines instead of coloured text.
- **Daily log files**: the file switches to a new `app-YYYY-MM-DD.log` at midnight, instead of keeping the start date, and dated files older than 28 days are deleted.
- **Request ID**: `RequestID()` also puts `requestId` in `c.Context()`. Pass `c.Context()` to this module's packages and their logs carry it.
- **Removed**: `gologger.SetPrettyPrint` (zap's JSON encoder writes one line per entry) and the exported `gologger.LogFileHook`.
- **Stack traces**: Error-level entries and above include a `stacktrace`.
- **Flush on exit**: call `defer log.Sync()` in `main`.

## Upgrading from v1

Change imports from `github.com/the-lanky/go-utils/...` to `github.com/the-lanky/go-utils/v3/...`, then check these changes and the v2 changes above:

- **Encrypted format** (`gorabbit`, `goencrypt`): each message now carries a random IV in front of the ciphertext. Data and messages encrypted with v1 can't be decrypted by v2 or later, so upgrade every publisher and consumer together.
- **Secret length**: secrets must be exactly 16, 24 or 32 bytes; any other length stops the program at startup. An empty `gorabbit` secret now turns encryption off instead of crashing.
- **S3 bucket name**: `ProjectName` and the bucket argument are joined with `-` (`myproject-images`, not `myprojectimages`).
- **Errors**: Fiber's own errors (404 unknown route, 401, …) now keep their status instead of becoming 500.
- **Logging**: Postgres production query logging is at Warn level; packages given a nil logger no longer replace `gologger.Logger`.
- **Startup checks**: `goredis.New` stops the program if Redis is unreachable.

## Conventions

- Constructors take an optional `*zap.Logger`. Pass `nil` and the package builds its own with `gologger.NewLogger`; it never replaces your global logger.
- Constructors connect straight away and stop the program (`log.Fatal`) if the connection or configuration is invalid, so call them at startup.
- Config structs carry `mapstructure` tags, so they load directly from Viper.

## Quick start

`goconfig` and `goapp` remove the setup every service repeats. Each package stands alone, so use only the ones you want.

```go
type Config struct {
    App   goapp.Config                       `mapstructure:"app"`
    DB    gopostgres.GoPostgresConfiguration `mapstructure:"db"`
    Redis goredis.GoRedisConfig              `mapstructure:"redis"`
}

func main() {
    cfg := goconfig.MustLoad[Config]() // config.yaml, .env, then env vars (APP_PORT, DB_HOST, ...)
    prod := cfg.App.Env == "production"
    log := gologger.New(gologger.SetServiceName(cfg.App.Name), gologger.SetIsProduction(prod))

    pg := gopostgres.New(prod, cfg.DB, log)
    rdb := goredis.New(cfg.Redis, log, false)

    app := goapp.New(cfg.App, log) // recover, request ID, HTTP logs, /healthz, /readyz
    app.Register("postgres", pg)   // pinged by /readyz, closed on shutdown
    app.Register("redis", rdb)
    app.Fiber().Get("/orders", listOrders)

    if err := app.Run(); err != nil { // blocks until SIGTERM, then shuts down gracefully
        os.Exit(1)
    }
}
```

## Packages

| Package | Purpose |
|---|---|
| [`goconfig`](#goconfig) | Load config from defaults, YAML, `.env` and env vars into a struct |
| [`goapp`](#goapp) | Fiber app with default middleware, health checks, workers and graceful shutdown |
| [`gologger`](#gologger) | zap logger: colour console plus rotating JSON files |
| [`fiber/gomiddleware`](#fiber-middleware-errors-and-responses) | Request ID, request/response logging, Redis rate limiting |
| [`fiber/goerror`](#fiber-middleware-errors-and-responses) | App error codes mapped to HTTP status, Fiber error handler |
| [`fiber/gorequest`](#gorequest) | Request binding, Ozzo validation, pagination and sort parsing |
| [`fiber/goauth`](#goauth) | JWT verification and signing, typed claims, and role checks |
| [`fiber/goresponse`](#fiber-middleware-errors-and-responses) | `{message, data, meta}` JSON envelope with pagination |
| [`gohttp`](#gohttp) | Outbound HTTP, JSON helpers, request ID forwarding, and retries |
| [`db/gopostgres`](#gopostgres) | GORM Postgres with retries, health check, context transactions, named connections |
| [`db/gorepo`](#gorepo) | Generic GORM repositories with transaction-aware CRUD and pagination |
| [`db/gomigrate`](#gomigrate) | Embedded Postgres migrations, environment-specific seeds, and CLI commands |
| [`goredis`](#goredis) | Cache, cache-aside, locks, rate limiting, idempotency, Pub/Sub, Streams |
| [`gorabbit`](#gorabbit) | Topic publish/consume with optional AES encryption |
| [`goencrypt`](#goencrypt) | AES encrypt/decrypt of JSON values |
| [`gominio`](#gominio) | MinIO upload and download |
| [`aws/gos3`](#gos3) | S3 upload |
| [`gomail`](#gomail) | SMTP with HTML templates |

### goconfig

```go
cfg, err := goconfig.Load[Config](
    goconfig.WithEnvPrefix("ORDERS"), // ORDERS_DB_HOST instead of DB_HOST
)
```

Values come from, lowest priority first:
1. `default:"..."` tags
2. `config.yaml` (`WithFile(path)` reads another file in any format Viper reads)
3. `.env` (`WithDotEnv(path)`)
4. environment variables

The default files are optional. A file named with `WithFile` or `WithDotEnv` must exist, and `""` turns that file off.

Keys come from the `mapstructure` tags. A key's environment variable is its path in upper snake case: `db.sslMode` is `DB_SSL_MODE` and `redis.master_name` is `REDIS_MASTER_NAME`. `env:"NAME"` gives one field its own variable name. Strings convert to durations (`"5s"`), comma-separated slices and the basic types.

```go
type DB struct {
    Host    string        `mapstructure:"host" required:"true"`
    Port    int           `mapstructure:"port" default:"5432"`
    Timeout time.Duration `mapstructure:"timeout" default:"5s"`
}
```

Fields tagged `required:"true"` that end up empty make `Load` return a `*goconfig.MissingError` listing every one, with their variable names. `MustLoad` stops the program instead. `WithViper(v)` loads through your own Viper instance, and `WithDecodeHook` adds conversions for your own types.

### goapp

```go
app := goapp.New(cfg.App, log)
app.Register("postgres", pg)
app.Background("emails", func(ctx context.Context) error {
    return rdb.Consume(ctx, emailConsumer, handleEmail) // ctx is cancelled at shutdown
})
app.OnStart(func(ctx context.Context) error { return warmCache(ctx) })
app.OnShutdown(func(ctx context.Context) error { return flushMetrics(ctx) })
app.Fiber().Get("/orders", listOrders) // the plain *fiber.App
err := app.Run()
```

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

### gologger

```go
log := gologger.New(
    gologger.SetServiceName("orders-api"),
    gologger.SetIsProduction(true), // Info level; Debug otherwise
    gologger.SetFields(map[string]any{"region": "ap-southeast-1"}),
)
defer log.Sync() // flush before exit

log.Info("order created", zap.String("orderId", id), zap.Int("items", n))
```

`New` also stores the logger in `gologger.Logger`. `NewLogger` returns one without touching the global.

**Output.** Development: coloured text on stdout, Debug level. Production: JSON on stdout, Info level. By default every entry is also written as a JSON line to `logs/app-YYYY-MM-DD.log`. A new file starts each day, a day's file is split at 10 MB (3 backups, gzip), and dated files older than 28 days are deleted. JSON lines have `@time`, `@level`, `@message`, `component`, `caller`, your fields, and `serviceName`, `isProduction` and the `SetFields` values. Options: `SetFileOutput(false)` turns the file off (stdout only, for containers), and `SetLogDir("/var/log/orders")` changes the directory.

**Scoping without `With`.** `Named` sets the `component` field. Names nest: `orders.GoRedis`.

```go
log := gologger.Named("orders")        // global logger, component=orders
repoLog := log.Named("repo")           // component=orders.repo
```

**Request ID everywhere.** `gomiddleware.RequestID()` puts `requestId` in `c.Context()`. Log from a handler with `gologger.Ctx`, and pass `c.Context()` down to repositories and clients. The logs from this module's packages (Redis, Postgres queries, RabbitMQ publish, MinIO/S3) then carry the same `requestId`.

```go
func (h *Handler) Create(c fiber.Ctx) error {
    ctx := c.Context()
    gologger.Ctx(ctx).Info("creating order", zap.String("user", uid)) // has requestId
    return h.repo.Create(ctx, order)                                   // its Redis/SQL logs too
}
```

Add your own request-scoped fields with `ctx = gologger.WithFields(ctx, zap.String("tenant", t))`. Inside your own types, `gologger.FromContext(ctx, myLogger)` adds the context fields to a logger you already hold. If you prefer loose key/value pairs to typed fields, use `log.Sugar().Infow("order created", "orderId", id)`.

**HTTP log redaction.** `HttpLogger` and `goerror.NewErrorHandler` always mask these:
- headers `Authorization`, `Proxy-Authorization`, `Cookie`, `Set-Cookie` and `X-Api-Key`;
- query parameters and JSON body keys (at any depth) whose names contain `password`, `token`, `secret`, `authorization` or `apiKey`.

Request and response bodies are cut to 4096 bytes. Options add to the defaults:

```go
opts := []gologger.HTTPOption{
    gologger.RedactHeaders("X-Session"),
    gologger.RedactBodyKeys("cardNumber", "pin"),
    gologger.MaxBodyBytes(1024),
}
app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(log, opts...)})
app.Use(gomiddleware.RequestID(), gomiddleware.HttpLogger(log, opts...))
```

### Fiber middleware, errors and responses

```go
const ErrUserNotFound goerror.GoFiberErrorCode = 1001

goerror.RegisterGoFiberError(
    map[goerror.GoFiberErrorCode]*goerror.GoFiberErrorCommon{
        ErrUserNotFound: {ClientMessage: "User not found"},
    },
    map[goerror.GoFiberErrorCode]int{
        ErrUserNotFound: fiber.StatusNotFound,
    },
)

app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(log)})
app.Use(gomiddleware.RequestID())   // must come before HttpLogger
app.Use(gomiddleware.HttpLogger(log))

res := goresponse.NewGoResponseClient()

app.Get("/users", func(c fiber.Ctx) error {
    users, total, err := svc.List(c.Context(), page, perPage)
    if err != nil {
        return goerror.ComposeClientError(goerror.UNKNOWN_ERROR, err)
    }
    return res.Jsonify(c, fiber.StatusOK, "OK", users, res.CreateMeta(page, perPage, total))
})

app.Get("/users/:id", func(c fiber.Ctx) error {
    u, err := svc.Get(c.Context(), c.Params("id"))
    if err != nil {
        return goerror.ComposeClientError(ErrUserNotFound, err)
    }
    return res.Jsonify(c, fiber.StatusOK, "OK", u, nil)
})
```

Errors respond as `{"message", "data", "code", "type"}`. The underlying error and its trace go to the log only. The handler picks the status like this (wrapped errors, using `%w`, count too):

- a `GoFiberErrorCommon`: the status registered for its code
- one of Fiber's own errors (`*fiber.Error`, such as 404 for an unknown route or `fiber.ErrUnauthorized`): Fiber's status and message, with code `0`
- anything else: `UNKNOWN_ERROR` with status 500

### gorequest

`Bind[T]` uses Fiber’s body, query, and route binders in that order. Use
`json`, `query`, and `uri` tags for the corresponding sources. When multiple
sources set the same field, the later source takes precedence. Ozzo validation
runs after binding and prefers `ValidateWithContext` over `Validate` when the
request type implements both.

```go
package main

import (
    validation "github.com/go-ozzo/ozzo-validation/v4"
    "github.com/go-ozzo/ozzo-validation/v4/is"
    "github.com/gofiber/fiber/v3"
    "github.com/the-lanky/go-utils/v3/fiber/goerror"
    "github.com/the-lanky/go-utils/v3/fiber/gorequest"
    "github.com/the-lanky/go-utils/v3/fiber/goresponse"
)

type orderItem struct {
    Quantity int `json:"qty"`
}

func (i orderItem) Validate() error {
    return validation.ValidateStruct(&i,
        validation.Field(&i.Quantity, validation.Min(1)),
    )
}

type createOrder struct {
    Email string      `json:"email"`
    Items []orderItem `json:"items"`
}

func (in *createOrder) Validate() error {
    return validation.ValidateStruct(in,
        validation.Field(&in.Email, validation.Required, is.Email),
        validation.Field(&in.Items, validation.Required, validation.Each()),
    )
}

func newApp() *fiber.App {
    app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(nil)})
    res := goresponse.NewGoResponseClient()

    app.Post("/orders", func(c fiber.Ctx) error {
        order, err := gorequest.Bind[createOrder](c)
        if err != nil {
            return err
        }
        return c.Status(fiber.StatusCreated).JSON(order)
    })
    app.Get("/orders", func(c fiber.Ctx) error {
        page := gorequest.Page(c, gorequest.WithAllowedSort("createdAt", "name"))
        // Pass page.Offset, page.PerPage and page.Sort to your list query.
        orders, total := []createOrder{}, 0
        return res.Jsonify(c, fiber.StatusOK, "OK", orders,
            res.CreateMeta(page.Page, page.PerPage, total))
    })
    return app
}
```

With `goerror.NewErrorHandler` or `goapp`, parse failures return HTTP 400
(`goerror.BAD_REQUEST`) and validation failures return HTTP 422
(`goerror.VALIDATION_ERROR`). Field errors use JSON names and mirror nested
objects and arrays. For example, if only the second item has an invalid
quantity, `data` contains `{"items":[null,{"qty":"must be no less than 1"}]}`.
For a validator that returns a single request-wide error, `data` contains its
message.

`Page` defaults to page 1 with 10 rows and caps `perPage` at 100. Invalid or
nonpositive values use the defaults. A sort such as `-createdAt,name` requests
descending `createdAt` followed by ascending `name`.
`WithAllowedSort` drops unlisted fields and an empty allowlist disables sorting.
Use an allowlist before mapping sort fields to database columns.
`WithDefaultPerPage` and `WithMaxPerPage` configure the page size and cap.
`WithMaxPerPage(0)` disables the cap.

### goauth

Mount JWT middleware before role checks. Missing or invalid tokens return
HTTP 401. A valid token missing any required role returns HTTP 403.

```go
import (
    "time"

    "github.com/gofiber/fiber/v3"
    "github.com/golang-jwt/jwt/v5"
    "github.com/the-lanky/go-utils/v3/fiber/goauth"
)

type userClaims struct {
    goauth.RoleClaims
    Tenant string `json:"tenant"`
}

func registerUsers(app *fiber.App, secret []byte) error {
    auth, err := goauth.JWT(goauth.Config{
        Secret: secret,
        Issuer: "accounts",
        Audience: "users-api",
        Claims: func() jwt.Claims { return new(userClaims) },
    })
    if err != nil {
        return err
    }
    users := app.Group("/users", auth, goauth.RequireRoles("reader"))
    users.Get("/me", func(c fiber.Ctx) error {
        claims, _ := goauth.Claims[*userClaims](c)
        return c.JSON(fiber.Map{"id": claims.Subject, "tenant": claims.Tenant})
    })
    return nil
}

func signUserToken(secret []byte, id, tenant string) (string, error) {
    return goauth.Sign(userClaims{
        RoleClaims: goauth.RoleClaims{
            RegisteredClaims: jwt.RegisteredClaims{
                Subject: id,
                Issuer: "accounts",
                Audience: jwt.ClaimStrings{"users-api"},
                ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute)),
            },
            Roles: []string{"reader"},
        },
        Tenant: tenant,
    }, goauth.SignConfig{Algorithm: "HS256", Key: secret})
}
```

HMAC defaults to HS256, which requires a secret of at least 32 bytes.
Asymmetric verification takes a parsed public key and an explicit algorithm
allowlist. Expiration is required by default. Use `Issuer`, `Audience`,
and `Leeway` to configure claim checks. The default token source is
`Authorization: Bearer <token>`. To select a raw token from another source,
set `TokenLookup` to `header:X-Token`, `cookie:session`, or `query:token`.
When logging incoming requests, use `gologger.RedactHeaders` or
`gologger.RedactBodyKeys` for custom names that the default rules do not cover.

Without a claims factory, use `Claims[jwt.MapClaims](c)`. A custom factory
returns a fresh claims value for every request. Use `ClaimsFrom[T](ctx)` in
code that receives a standard context. The subject is available in context
logs as `userId`. Role checks support `jwt.MapClaims` and custom claims with
`GetRoles() []string`, including types that embed `goauth.RoleClaims`.

### gohttp

Reuse a client across requests. Pass `c.Context()` from Fiber to forward the
request ID added by `gomiddleware.RequestID`.

```go
import (
    "context"
    "net/http"
    "time"

    "github.com/the-lanky/go-utils/v3/gohttp"
    "go.uber.org/zap"
)

type product struct {
    Name string `json:"name"`
}

func newCatalogClient(baseURL string, log *zap.Logger) (*gohttp.Client, error) {
    return gohttp.New(gohttp.Config{
        BaseURL: baseURL,
        Timeout: 3 * time.Second,
        Headers: http.Header{"X-Service": {"orders"}},
        Retries: 2,
    }, log)
}

func fetchProduct(ctx context.Context, client *gohttp.Client) (product, error) {
    return gohttp.GetJSON[product](ctx, client, "products/42")
}
```

`PostJSON[Req, Res]` encodes the request and decodes the response. Both JSON
helpers return a `*gohttp.StatusError` with the status code and up to 64 KiB
of the response body on a non-2xx response. Use `Do` for a standard
`*http.Request` and close the returned body yourself. Use `HTTP()` to access
the underlying client. Relative paths resolve under the base URL directory.

The default timeout is 10 seconds per attempt. Use the request context to
limit the total time spent across attempts and retry waits. Set `Retries`
to enable exponential backoff with jitter on 5xx, 429, and network errors.
On 429 the client waits at least as long as a valid `Retry-After` specifies.
Retries apply to idempotent methods with replayable bodies. To also retry
POST and other non-idempotent methods, set `RetryNonIdempotent`.

Redirect responses are returned by default. Use `WithHTTPClient` to supply
your own transport or redirect policy. Outbound logs include the redacted
URL, method, status, and timing. Use `WithLogOptions` to redact additional
query keys and `WithRequestIDForwarding(false)` to disable ID forwarding.

### gopostgres

```go
pg, err := gopostgres.Open(ctx, isProduction, gopostgres.GoPostgresConfiguration{
    Host: "localhost", Port: "5432", User: "app", Password: "secret",
    Database: "orders", SSLMode: "disable",
    ApplicationName: "orders-api", ConnectTimeout: 5 * time.Second,
    Retries: 5, RetryInterval: 3 * time.Second,
}, log)
if err != nil {
    return err
}
defer pg.Close()

// readiness probe
app.Get("/readyz", func(c fiber.Ctx) error { return pg.Ping(c.Context()) })
```

`Open` returns an error; `New(isProduction, config, log)` does the same but stops the program when it can't connect. `URL`, when set (a `postgres://` URL or a `key=value` string), is used instead of the individual fields. Field values are escaped, so passwords may contain any character. Retries wait `RetryInterval` between attempts and stop when `ctx` is cancelled. Pass GORM settings with `gopostgres.WithGormConfig(&gorm.Config{...})`.

Defaults: 10 idle and 100 open connections, 1 h connection lifetime, no idle timeout, 2 s slow-query threshold, `sslmode=disable`. SQL logs go through the zap logger with `source=gorm` and `sql`, `rows` and `elapsed` fields: every query when `EnableQueryLogging` is on, otherwise only slow queries and errors. "Record not found" is not logged.

#### Transactions

Keep the transaction in `context`, so repositories take only `ctx` and work the same inside and outside a transaction:

```go
tr := gopostgres.NewGoPostgresTransaction(pg.Database())

type OrderRepo struct{ db *gorm.DB }

func (r *OrderRepo) Create(ctx context.Context, o *Order) error {
    return gopostgres.Conn(ctx, r.db).Create(o).Error // joins the ctx transaction if any
}

err := tr.Run(ctx, func(ctx context.Context) error {
    if err := orders.Create(ctx, &order); err != nil {
        return err // rolls back
    }
    return stock.Reserve(ctx, order.Items) // same transaction
})
```

A `Run` (or `WithTransaction`) called with a ctx that already carries a transaction on the same database runs in a savepoint: its error rolls back only its own work. A panic rolls back and is re-raised. Pass `&sql.TxOptions{Isolation: sql.LevelSerializable}` or `ReadOnly: true` as the last argument to set isolation or read-only (outer transaction only).

`WithTransaction(ctx, func(tx *gorm.DB) error {...})` is still there if you prefer passing `tx` explicitly.

#### Several databases

```go
gopostgres.Register("reporting", reportingPG.Database())

db, err := gopostgres.Connection("reporting")   // errors.Is(err, gopostgres.ErrConnectionNotFound)
tr, err := gopostgres.Transaction("reporting")
```

Transactions in ctx are kept per database, so `Conn(ctx, reportingDB)` never returns the orders database's transaction. The older `SetupPostgreConnection`, `SetupPostgreTransaction`, `GetPostgre*` and `GoTransaction` still work but are deprecated.

### gorepo

`gorepo.New[Model](db)` builds a repository for a GORM model struct. It provides
`Find`, `First`, `List`, `Paginate`, `Create`, `Update`, `Updates`, `Delete`,
`Exists`, and `Count`. Methods join the transaction carried by
`gopostgres.NewGoPostgresTransaction(db).Run(ctx, fn)`. Embed the repository to
add model-specific methods and use `repo.DB(ctx)` for custom GORM queries.

```go
package orders

import (
    "context"

    "github.com/the-lanky/go-utils/v3/db/gorepo"
    "github.com/the-lanky/go-utils/v3/fiber/gorequest"
    "gorm.io/gorm"
)

type Order struct {
    ID     uint
    Name   string
    Active bool
}

func listActive(ctx context.Context, db *gorm.DB, page gorequest.PageQuery) ([]Order, int64, error) {
    repo := gorepo.New[Order](db)
    return repo.Paginate(ctx, page,
        gorepo.Where("active = ?", true),
        gorepo.OrderBy(page.Sort, map[string]string{"name": "name"}),
    )
}
```

`Paginate` returns the total before applying the page limit and offset. Use
`OrderBy` to map public sort keys to database columns. Missing rows match both
`gorepo.ErrNotFound` and `gorm.ErrRecordNotFound` with `errors.Is`. `Update`
writes nonzero fields and requires the model's primary key. Use `Updates` with
a map to write zero values.

### gomigrate

Keep SQL migration pairs under `migrations/` and optional seed pairs under
`seeds/<env>/`. Use UTC timestamp filenames such as
`20261219093000_create_orders.up.sql` and
`20261219093000_create_orders.down.sql`. Embed the directories in the service
binary and pass the filesystem and `pg.SQL()` to `gomigrate.New`.

```go
package main

import (
    "context"
    "embed"

    "github.com/the-lanky/go-utils/v3/db/gomigrate"
    "github.com/the-lanky/go-utils/v3/db/gopostgres"
    "github.com/the-lanky/go-utils/v3/goapp"
)

//go:embed migrations seeds
var migrations embed.FS

func run(ctx context.Context, app *goapp.App, pg gopostgres.GoPostgres, env string, args []string) error {
    m, err := gomigrate.New(pg.SQL(), migrations, nil, gomigrate.WithSeedEnv(env))
    if err != nil {
        return err
    }
    if len(args) > 0 && args[0] == "migrate" {
        return gomigrate.RunCLI(ctx, m, args[1:])
    }
    app.OnStart(m.Up)
    return app.RunContext(ctx)
}
```

For production, run `./app migrate up` as a deployment job or init container.
The CLI supports `up [n]`, `down [n]`, `down all --yes`, `to <version>`,
`status`, `version`, `force <version>`, `seed`, and `seed status`.
`create <name> [--seed]` writes an empty timestamped pair in the configured
directory on disk. Rebuild the service to include new files.

Postgres advisory locks serialize migrations that use the same version
table. `WithLockTimeout` controls lock waits. Cancelling the context asks
golang-migrate to stop between files and lets the current SQL file finish.
For a dirty version, inspect and repair the database before using `force` to
record the version the schema actually matches. Wrap multi-statement files in
`BEGIN` and `COMMIT` where supported. Operations such as
`CREATE INDEX CONCURRENTLY` require a file without an explicit transaction.

Seed scripts should be idempotent, for example by using
`ON CONFLICT DO NOTHING`. Each seed history uses a separate table from schema
migrations. Choose one seed environment per database or give each
environment a distinct version table with `WithSeedTable`.

### goredis

Requires Redis 6.2 or newer. Every helper below adds `KeyPrefix` to the keys, channels and streams you pass in.

```go
rdb, err := goredis.Open(ctx, goredis.GoRedisConfig{
    URL:         "rediss://user:pass@cache:6380/0", // or Addr/Username/Password/Database/TLS
    KeyPrefix:   "orders",                          // "user:1" is stored as "orders:user:1"
    NotFoundTTL: 30 * time.Second,                  // cache "not found" in GetOrLoad
}, log)
if err != nil {
    return err
}
defer rdb.Close()
// goredis.New(conf, log, debug) still works: it pings with a 5s timeout and stops the program on failure.
```

Give several `Addrs` for a Cluster or `MasterName` for Sentinel. Leave pool size and timeouts at zero to use go-redis defaults. `WithRedisOptions` lets you change anything else. `rdb.Ping(ctx)` is for health checks. `rdb.Client()` returns the raw go-redis client for any other command (counters, hashes, sorted sets). Keys given to the raw client are not prefixed, so build them with `rdb.Key("user", id)`.

**Cache**

```go
_ = rdb.Save(ctx, "user:1", user, 10*time.Minute)
err := rdb.Get(ctx, "user:1", &u)      // goredis.ErrNotFound when missing
_ = rdb.Delete(ctx, "user:1", "user:2")
_ = rdb.DeleteByPattern(ctx, "user:*", 100)

// Cache-aside: on a miss, concurrent callers share one load.
u, err := goredis.Remember(ctx, rdb, "user:"+id, 10*time.Minute, func(ctx context.Context) (User, error) {
    return repo.Find(ctx, id) // return goredis.ErrNotFound to cache the miss for NotFoundTTL
})
```

`Remember` (typed) and `GetOrLoad` (with a `dest` pointer) do the following:
- They treat a Redis error as a miss, so an outage slows the service but doesn't break it.
- They vary each TTL by ±10% (`TTLJitter`) so keys written together don't expire together.

**Distributed lock**, for example a cron job that must run on only one replica:

```go
lock, err := rdb.TryLock(ctx, "lock:daily-report", time.Minute) // goredis.ErrLockNotAcquired if held
if errors.Is(err, goredis.ErrLockNotAcquired) {
    return nil // another replica is running it
}
defer lock.Unlock(ctx)
// rdb.Lock(ctx, key, ttl) waits until the lock is free or ctx ends.
// lock.Refresh(ctx, ttl) extends a long job; ErrLockLost means the lock expired and someone else may hold it.
```

**Rate limiting** uses a sliding window, and denied hits aren't counted:

```go
res, err := rdb.Allow(ctx, "otp:"+phone, 3, 10*time.Minute) // res.Allowed, res.Remaining, res.RetryAfter

// Fiber middleware (429 + Retry-After; lets requests through if Redis is down unless FailClosed)
auth := app.Group("/auth", gomiddleware.RateLimit(rdb, gomiddleware.RateLimitConfig{
    Name: "auth", Limit: 5, Window: time.Minute, // KeyFunc defaults to the client IP
}))
auth.Post("/login", loginHandler)
```

**Idempotency keys**, for retried POSTs or messages delivered twice:

```go
var out PaymentResult
replayed, err := rdb.Idempotent(ctx, "pay:"+c.Get("Idempotency-Key"), 24*time.Hour, &out,
    func(ctx context.Context) (any, error) { return payments.Charge(ctx, req) })
// The first call runs fn and stores its result. Repeats get the stored result with replayed=true.
// goredis.ErrInProgress while the first call is still running. A failure frees the key for a retry.
```

**Pub/Sub** is fire and forget: subscribers that aren't connected miss the message. Use it for signals every instance should see:

```go
go rdb.Subscribe(ctx, func(ctx context.Context, m goredis.Message) error {
    var ev Invalidate
    if err := m.Decode(&ev); err != nil {
        return err
    }
    localCache.Delete(ev.Key)
    return nil
}, "cache-invalidate") // blocks until ctx ends; handler errors and panics are logged

_ = rdb.Publish(ctx, "cache-invalidate", Invalidate{Key: "user:1"})
```

**Streams** are a durable job queue with consumer groups:

```go
_, err := rdb.Produce(ctx, "emails", Email{To: "a@b.c"}, goredis.WithMaxLen(100_000))

err := rdb.Consume(ctx, goredis.ConsumerConfig{
    Stream: "emails", Group: "mailer", Concurrency: 4,
    RetryAfter: 30 * time.Second, MaxDeliveries: 5, // then moved to "emails:dead"
}, func(ctx context.Context, m goredis.StreamMessage) error {
    var e Email
    if err := m.Decode(&e); err != nil {
        return err
    }
    return mailer.Send(ctx, e) // nil acknowledges; an error or panic retries after RetryAfter
})
// Consume blocks until ctx ends, then waits for in-flight messages (up to Block, default 2s).
```

- Delivery is at least once, so make handlers idempotent: `rdb.Idempotent(ctx, "email:"+m.ID, ...)`.
- A message pending longer than `RetryAfter` is retried, including one left behind by a crashed worker. So set `RetryAfter` longer than your slowest handler.
- Dead-letter entries keep the original `data` and add `source_id`, `deliveries` and `error`.
- Pick RabbitMQ (`gorabbit`) when you need routing, delayed messages or very high volume. Pick Streams when you already run Redis and want simple queues.

### gorabbit

Open a client at startup and register it for readiness and shutdown. Run
`Consume` as a `goapp.Background` worker.

```go
import (
    "context"

    "github.com/the-lanky/go-utils/v3/goapp"
    "github.com/the-lanky/go-utils/v3/gorabbit"
)

func registerOrders(ctx context.Context, app *goapp.App, dsn string,
    handle gorabbit.ConsumerFunc,
) (*gorabbit.Client, error) {
    rbt, err := gorabbit.Open(ctx, gorabbit.GoRabbitConfiguration{}, app.Logger(),
        gorabbit.WithURL(dsn))
    if err != nil {
        return nil, err
    }
    app.Register("rabbitmq", rbt)
    app.Background("orders", func(ctx context.Context) error {
        return rbt.Consume(ctx, gorabbit.GoRabbitConsumerMessages{
            "orders-service": {
                "order.created": {Consume: handle},
            },
        })
    })
    return rbt, nil
}

func publishOrder(ctx context.Context, rbt *gorabbit.Client, order any) error {
    return rbt.Publish(ctx, gorabbit.GoRabbitPublisherOption{
        Topic: "order.created", Message: order, Retries: 3, RetryDelay: 500,
    })
}
```

`Consume` declares the durable topic exchange `exchange` and subscribes
on a dedicated connection. Publishers need that exchange to exist before
sending. On context cancellation, `Consume` stops taking deliveries and
waits for running handlers. A handler should return promptly during
shutdown. `Ping` checks the publishing connection and channel, which the
driver monitors with broker heartbeats. `Connection()` and `Channel()`
expose the publishing connection and channel.

Deliveries are auto-acknowledged. If a handler errors or panics, the
failure is logged and the queue continues with the next delivery. The
existing `Secret` setting still controls message encryption. The legacy
`New`, `Listen`, and `GoRabbit` API is deprecated.

### goencrypt

```go
c := goencrypt.New("0123456789abcdef0123456789abcdef") // 16, 24 or 32 bytes, panics otherwise
enc, err := c.Encrypt(map[string]any{"id": 1})
plain, err := c.Decrypt(enc) // JSON bytes
```

Each call uses a fresh random IV stored in front of the ciphertext, so any instance with the same secret can decrypt.

### gominio

```go
import (
    "context"
    "mime/multipart"

    "github.com/the-lanky/go-utils/v3/goapp"
    "github.com/the-lanky/go-utils/v3/gominio"
)

func registerMinio(ctx context.Context, app *goapp.App, conf gominio.GoMinioConfig) (*gominio.Client, error) {
    client, err := gominio.Open(ctx, conf, app.Logger())
    if err != nil {
        return nil, err
    }
    app.Register("minio", client)
    return client, nil
}

func uploadAvatar(ctx context.Context, client *gominio.Client, file *multipart.FileHeader) (*gominio.UploadFileResponse, error) {
    info, err := client.MExtractFileInfo(file)
    if err != nil {
        return nil, err
    }
    return client.UploadFile(ctx, "avatars", info.ID+info.Ext, info.Buffer, info.Size, info.MimeType)
}
```

`ProjectName` is the existing bucket that `Ping` checks with `BucketExists`.
`GetFile(ctx, location, key)` returns an open temporary file. Close it
and remove it when finished. `Client()` exposes the MinIO SDK client.
`InitGoMinio` and `GoMinioClient` are deprecated.

### gos3

```go
import (
    "context"
    "io"
    "time"

    "github.com/the-lanky/go-utils/v3/aws/gos3"
    "github.com/the-lanky/go-utils/v3/goapp"
)

func registerS3(ctx context.Context, app *goapp.App, conf gos3.GoS3Config) (*gos3.Client, error) {
    client, err := gos3.Open(ctx, conf, app.Logger(), gos3.WithHealthBucket("myproject-images"))
    if err != nil {
        return nil, err
    }
    app.Register("s3", client)
    return client, nil
}

func openImage(ctx context.Context, client *gos3.Client, key string) (io.ReadCloser, error) {
    return client.GetFile(ctx, "images", key)
}

func imageURL(ctx context.Context, client *gos3.Client, key string) (string, error) {
    return client.PresignGet(ctx, "images", key, 15*time.Minute)
}
```

With `ProjectName: "myproject"`, passing `"images"` to `UploadFile`,
`GetFile`, or `PresignGet` selects the `myproject-images` bucket.
`Ping` calls `HeadBucket` with `ProjectName` by default. Use
`WithHealthBucket` to supply a different full bucket name. Close the
`GetFile` body after reading it. Path-style addressing is enabled by
default, and `Client()` exposes the SDK client. Leave both static
credential fields empty to use the AWS credential chain. `InitGoS3` and
`GoS3Client` are deprecated.

### gomail

```go
import (
    "context"

    "github.com/the-lanky/go-utils/v3/goapp"
    "github.com/the-lanky/go-utils/v3/gomail"
)

func registerMailer(app *goapp.App, conf gomail.GoMailConfig) (*gomail.Mailer, error) {
    mailer, err := gomail.Open(conf, gomail.WithLogger(app.Logger()))
    if err != nil {
        return nil, err
    }
    app.Register("smtp", mailer)
    return mailer, nil
}

func sendWelcome(ctx context.Context, mailer *gomail.Mailer, email string, data any) error {
    body, err := mailer.RenderTemplate("welcome.html", data)
    if err != nil {
        return err
    }
    return mailer.Send(ctx, gomail.Message{
        Subject: "Welcome",
        To: []string{email},
        Body: body,
    })
}
```

Each operation opens and closes its own SMTP connection. `Ping` dials
and issues `NOOP`. SMTP uses STARTTLS when offered and implicit TLS
on port 465. `Send` supports PLAIN and CRAM-MD5 by default. Configure
another mechanism with `WithDialerOptions` and `smtp.Auth`. The legacy
`Init`, `NewEmail`, and `SendMail` API is deprecated.

## Development

```sh
go build ./... && go vet ./... && go test -race ./...
```

Integration tests run when the corresponding service is configured:

```sh
docker run --rm -d -p 56379:6379 redis:7
GOREDIS_TEST_URL=redis://localhost:56379/0 go test -race ./goredis/

docker run --rm -d -p 55432:5432 -e POSTGRES_PASSWORD='p@ss word' postgres:16
GOPOSTGRES_TEST_URL='postgres://postgres:p%40ss%20word@localhost:55432/postgres?sslmode=disable' go test -race ./db/...

docker run --rm -d -p 127.0.0.1:55672:5672 rabbitmq:4-alpine
GORABBIT_TEST_URL=amqp://guest:guest@127.0.0.1:55672/ go test -race ./gorabbit/
```
