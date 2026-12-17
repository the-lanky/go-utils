# Go Utils Functions

![GitHub tag (latest by date)](https://img.shields.io/github/v/tag/the-lanky/go-utils?label=version)

[![Go Reference](https://pkg.go.dev/badge/github.com/the-lanky/go-utils/v2.svg)](https://pkg.go.dev/github.com/the-lanky/go-utils/v2)

Helpers for Go services built on [Fiber v3](https://github.com/gofiber/fiber): logging, HTTP middleware, error and response formats, and clients for Postgres, Redis, RabbitMQ, MinIO, S3 and SMTP.

```sh
go get github.com/the-lanky/go-utils/v2
```

```go
import "github.com/the-lanky/go-utils/v2/gologger"
```

Requires Go 1.24 or newer.

## Upgrading from v1

Change imports from `github.com/the-lanky/go-utils/...` to `github.com/the-lanky/go-utils/v2/...`, then check these changes:

- **Encrypted format** (`gorabbit`, `goencrypt`): each message now carries a random IV in front of the ciphertext. Data and messages encrypted with v1 can't be decrypted by v2, so upgrade every publisher and consumer together.
- **Secret length**: secrets must be exactly 16, 24 or 32 bytes; any other length stops the program at startup. An empty `gorabbit` secret now turns encryption off instead of crashing.
- **S3 bucket name**: `ProjectName` and the bucket argument are joined with `-` (`myproject-images`, not `myprojectimages`).
- **Errors**: Fiber's own errors (404 unknown route, 401, …) now keep their status instead of becoming 500.
- **Logging**: Postgres production query logging is at Warn level; packages given a nil logger no longer replace `gologger.Logger`.
- **Startup checks**: `goredis.New` stops the program if Redis is unreachable.

## Conventions

- Constructors take an optional `*logrus.Logger`. Pass `nil` and the package builds its own with `gologger.NewLogger`; it never replaces your global logger.
- Constructors connect straight away and stop the program (`log.Fatalf`) if the connection or configuration is invalid, so call them at startup.
- Config structs carry `mapstructure` tags, so they load directly from Viper.

## Packages

| Package | Purpose |
|---|---|
| [`gologger`](#gologger) | logrus logger: colour console plus rotating JSON files |
| [`fiber/gomiddleware`](#fiber-middleware-errors-and-responses) | Request ID and request/response logging |
| [`fiber/goerror`](#fiber-middleware-errors-and-responses) | App error codes mapped to HTTP status, Fiber error handler |
| [`fiber/goresponse`](#fiber-middleware-errors-and-responses) | `{message, data, meta}` JSON envelope with pagination |
| [`db/gopostgres`](#gopostgres) | GORM Postgres with retries, health check, context transactions, named connections |
| [`goredis`](#goredis) | JSON cache helpers |
| [`gorabbit`](#gorabbit) | Topic publish/consume with optional AES encryption |
| [`goencrypt`](#goencrypt) | AES encrypt/decrypt of JSON values |
| [`gominio`](#gominio) | MinIO upload and download |
| [`aws/gos3`](#gos3) | S3 upload |
| [`gomail`](#gomail) | SMTP with HTML templates |

### gologger

```go
log := gologger.New(
    gologger.SetServiceName("orders-api"),
    gologger.SetIsProduction(true), // Info level; Debug otherwise
    gologger.SetPrettyPrint(false),
    gologger.SetFields(map[string]any{"region": "ap-southeast-1"}),
)
```

`New` also stores the logger in `gologger.Logger`. `NewLogger` returns one without touching the global. Files go to `logs/app-YYYY-MM-DD.log` (10 MB per file, 3 backups, 28 days, gzip).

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

Defaults: 10 idle and 100 open connections, 1 h connection lifetime, no idle timeout, 2 s slow-query threshold, `sslmode=disable`. SQL logs go through the logrus logger (field `source=gorm`): every query when `EnableQueryLogging` is on, otherwise only slow queries and errors. "Record not found" is not logged.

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

### goredis

```go
rdb := goredis.New(goredis.GoRedisConfig{Addr: "localhost:6379", Database: 0}, log, false)

_ = rdb.Save(ctx, "user:1", user, 10*time.Minute)
var u User
err := rdb.Get(ctx, "user:1", &u) // redis.Nil when missing
_ = rdb.DeleteByPattern(ctx, "user:*", 100)
```

`New` pings Redis and stops the program if it can't connect.

### gorabbit

```go
rbt := gorabbit.New(gorabbit.GoRabbitConfiguration{
    Host: "localhost", Port: "5672", User: "guest", Password: "guest",
    Secret: "", // empty = no encryption; otherwise exactly 16, 24 or 32 bytes
}, log)
defer rbt.Close()

rbt.Listen(gorabbit.GoRabbitConsumerMessages{
    "orders-service": { // queue
        "order.created": {Consume: func(msg amqp091.Delivery) error {
            return handle(msg.Body)
        }},
    },
})

err := rbt.Publisher().Publish(ctx, gorabbit.GoRabbitPublisherOption{
    Topic: "order.created", Message: order, Retries: 3, RetryDelay: 500,
})
```

Messages go through a durable topic exchange named `exchange` as JSON. Deliveries are auto-acknowledged: a consumer that returns an error or panics is logged with its stack, that message is dropped, and the queue carries on with the next one. With a secret, each message is AES-CFB encrypted with a random IV sent in front of the ciphertext, so publishers and consumers must use the same secret and library version.

### goencrypt

```go
c := goencrypt.New("0123456789abcdef0123456789abcdef") // 16, 24 or 32 bytes, panics otherwise
enc, err := c.Encrypt(map[string]any{"id": 1})
plain, err := c.Decrypt(enc) // JSON bytes
```

Each call uses a fresh random IV stored in front of the ciphertext, so any instance with the same secret can decrypt.

### gominio

```go
gominio.InitGoMinio(gominio.GoMinioConfig{
    Endpoint: "localhost:9000", AccessKey: "...", SecretKey: "...",
    ProjectName: "my-bucket", UseSSL: false,
}, log)

info, err := gominio.GoMinioClient.MExtractFileInfo(fileHeader) // from c.FormFile
up, err := gominio.GoMinioClient.UploadFile(ctx, "avatars", info.ID+info.Ext, info.Buffer, info.Size, info.MimeType)

f, err := gominio.GoMinioClient.GetFile(ctx, "avatars", "abc.png")
defer os.Remove(f.Name())
defer f.Close()
```

`ProjectName` is the bucket, and it must already exist.

### gos3

```go
gos3.InitGoS3(ctx, gos3.GoS3Config{
    Region: "ap-southeast-1", BaseEndpoint: "https://s3.ap-southeast-1.amazonaws.com",
    AccessKeyID: "...", SecretAccessKey: "...", ProjectName: "myproject",
}, log)

res, err := gos3.GoS3Client.UploadFile(ctx, "images", "a.png", file) // bucket "myproject-images"
```

The bucket is `ProjectName` and the bucket argument joined with `-` (just `ProjectName` when the argument is empty). Path-style addressing is enabled, so S3-compatible stores work too.

### gomail

```go
gomail.Init(gomail.GoMailConfig{
    Host: "smtp.example.com", Port: 587, Username: "...", Password: "...",
    From: "no-reply@example.com", RootTemplate: "templates/mail",
})

m := gomail.NewEmail("Welcome", []string{"user@example.com"}, "", nil) // "" uses config From
if err := m.LoadTemplate("welcome.html", data); err != nil { ... }
err := m.SendMail("") // "" sends the loaded template
```

STARTTLS is used when the server offers it; port 465 uses implicit TLS.

## Development

```sh
go build ./... && go vet ./... && go test -race ./...
```
