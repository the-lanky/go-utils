# Upgrading go-utils

## Upgrading from v3 (planned)

> **Not released.** This is the plan for v4, which has no date yet. The
> details may still change; see N7 in [the roadmap](ROADMAP.md).
> Steps marked **v3 today** already work on v3, so you can make them now and
> have less to do when v4 arrives.

Change imports from `.../go-utils/v3/...` to `.../go-utils/v4/...`, then
check the changes below.

### Deprecated APIs are removed

Every identifier listed under [Deprecated in v3](#deprecated-in-v3) is gone:
the gopostgres connection maps and `Setup*`/`Get*` helpers, gomail's
`SendMailOption`, `Init`, `NewEmail`, `RenderTemplate`, `WithDialerOptions`
and `Dialer`, gominio's `InitGoMinio`, gos3's `InitGoS3`, and gorabbit's
legacy `New`, `GoRabbit`, `Listen` and `RetryDelay`. **v3 today:** move to the
replacement in that table; `go vet` and your editor flag every deprecated use.

`gomail.Message` keeps its fields but is no longer the same type as
`SendMailOption`, so a conversion between the two stops compiling.

### Constructors have one shape

Every client takes `Open(ctx, cfg, log, opts...)`, and `New` takes the same
arguments and logs fatally instead of returning an error.

```go
// gopostgres: isProduction is gone. It only picked the nil-logger fallback's
// format; set that once for every package instead.
db, err := gopostgres.Open(ctx, true, cfg, log)  // v3
gologger.SetFallback(gologger.SetIsProduction(true))
db, err := gopostgres.Open(ctx, cfg, log)        // v4

// goredis
rdb := goredis.New(cfg, log, true)                       // v3
rdb := goredis.New(ctx, cfg, log, goredis.WithDebug(true)) // v4

// gorabbit: New is the fatal form of Open and returns *Client.
client := gorabbit.New(ctx, cfg, log, gorabbit.WithManualAck()) // v4

// gomail: Open takes ctx and log like the others; WithLogger goes.
mailer, err := gomail.Open(cfg, gomail.WithLogger(log)) // v3
mailer, err := gomail.Open(ctx, cfg, log)               // v4
```

**v3 today:** for goredis and gorabbit, use `Open` (it already has the v4
shape). gominio and gos3 don't change.

### Storage goes through gostorage

gominio's `UploadFile`, `GetObject`, `GetFile`, `ExtractFileInfo` and
`MExtractFileInfo`, and gos3's `UploadFile`, `GetFile` and `PresignGet`, are
removed. Use the bucket handle. **v3.3.0 and later:** `Bucket(name)` and
`gostorage` already work.

```go
// v3 (removed in v4)
res, err := minioClient.UploadFile(ctx, "docs", "a.pdf", buf, size, "application/pdf")
link, err := s3Client.PresignGet(ctx, "files", "a.pdf", time.Hour)

// v3.3.0 and later, and v4
files := minioClient.Bucket("")
info, err := files.Put(ctx, "docs/a.pdf", r, size, "application/pdf")
link, err := s3Client.Bucket("files").PresignGet(ctx, "a.pdf", time.Hour)
```

gominio keys change shape: `UploadFile(ctx, location, key, ...)` stored the
object at `location/key`, so pass that joined path as the `Bucket` key.

### gorabbit handlers take a context

`ConsumerFunc` gains a `context.Context`, and `Queue.Handlers` and
`HandlerFunc` go, since every handler then has one.

```go
// v3
Topics: map[string]gorabbit.ConsumerFunc{"order.created": func(msg amqp091.Delivery) error { ... }}
// v4
Topics: map[string]gorabbit.ConsumerFunc{"order.created": func(ctx context.Context, msg amqp091.Delivery) error { ... }}
```

**v3.3.0 and later:** register handlers in `Queue.Handlers` with
`HandlerFunc`, which already has the v4 signature; moving them to `Topics` in
v4 is then a rename.

### goencrypt returns errors and defaults to AES-GCM

`New` returns an error instead of panicking on a bad key length. `MustNew`
keeps the old behaviour for startup code.

```go
enc := goencrypt.New(secret)          // v3: panics on a bad key
enc, err := goencrypt.New(secret)     // v4
enc := goencrypt.MustNew(secret)      // v4: panics on a bad key
```

Encrypting uses AES-GCM by default, in goencrypt and gorabbit, and the
`WithAEAD()` options go. `Decrypt` still reads both formats. If some readers
still run v3 releases older than v3.2.0, which can't read AES-GCM, pass
`WithLegacyCFB()` until they are upgraded. **v3 today:** upgrade every reader
to v3.2.0 or later, then turn on `WithAEAD()` where you encrypt; after that,
v4's default changes nothing for you.

## Upgrading from v2

Change imports from `.../go-utils/v2/...` to `.../go-utils/v3/...`, then
check the changes below.

### Requirements

- **Go 1.27** or later.
- **Stable Fiber v3** (v3.8 or later) instead of v3.0.0-beta.4. When you
  upgrade go-utils, Go also raises your service's own Fiber version, so check
  that your handlers and middleware still build against Fiber's stable API.

### Logging: zap replaces logrus

v3 replaces logrus with [zap](https://github.com/uber-go/zap).

- **Logger type**: every constructor, `gologger.New`/`NewLogger`, `gologger.Logger` and `RateLimitConfig.Log` use `*zap.Logger` instead of `*logrus.Logger`. In tests, pass `zap.NewNop()` instead of a logrus logger writing to `io.Discard`.
- **Structured messages**: package logs are short messages with typed fields (`stream`, `key`, `queue`, `error`, …) plus a `component` field (`GoRedis`, `GoRabbit`, …), instead of `[GoRedis] ...` text. Update any log searches or alerts that match the old text.
- **HTTP logs**: `HttpLogger` and the error handler log `http request`, `http response` or `http error` with the record in an `http` field, instead of one JSON string in `@message`. Sensitive headers, query parameters and JSON body keys are now masked and bodies are cut to 4 KB (see [gologger](../gologger/README.md)).
- **Production stdout is JSON**: with `SetIsProduction(true)` stdout gets JSON lines instead of coloured text.
- **Daily log files**: the file switches to a new `app-YYYY-MM-DD.log` at midnight, instead of keeping the start date, and dated files older than 28 days are deleted.
- **Request ID**: `RequestID()` also puts `requestId` in `c.Context()`. Pass `c.Context()` to this module's packages and their logs carry it.
- **Removed**: `gologger.SetPrettyPrint` (zap's JSON encoder writes one line per entry) and the exported `gologger.LogFileHook`.
- **Stack traces**: Error-level entries and above include a `stacktrace`.
- **Flush on exit**: call `defer log.Sync()` in `main`.

### Unknown routes return `Not Found`

Fiber's response for an unknown route used to have the message
`Cannot GET /path`. It is now just `Not Found`, and it still comes with
status 404. If a test or client checks for the old text, update it.

### gorabbit reconnects by default

`gorabbit` clients now reconnect by default. Before, a dropped connection
made `Consume` return an error, which stopped a `goapp.Background` worker
and the service with it, and `Publish` failed until a restart. Now `Consume`
redials and resubscribes, and `Publish` and `Ping` reopen the publishing
connection. The first connection still fails fast. Pass
`gorabbit.WithoutReconnect()` to keep the old behaviour.

Manual acknowledgement, dead-lettering and per-queue concurrency are opt-in
and change nothing unless you use them. See the
[gorabbit guide](../gorabbit/README.md#acknowledgement-and-retries).

## Behaviour changes within v3

### gorabbit message properties (v3.2.0)

Unencrypted messages are now published with `ContentType: application/json`
instead of `text/plain`. Encrypted messages keep `text/plain`. If a consumer
outside go-utils checks the content type, update it. `AppId` and `UserId`
from `GoRabbitPublisherOption` are now sent, where before they were ignored.
A `UserId` that doesn't match the connected user makes RabbitMQ drop the
message, so remove any placeholder value you may have set.

### Nil-logger fallbacks follow one rule (v3.2.0)

Every package given a nil logger now builds it with `gologger.Fallback`, so
all fallbacks use the same defaults: coloured text at Debug level, plus the
daily file in `logs/`. goapp and gopostgres still take production mode from
their config. Two fallbacks change:

- **goredis** no longer forces production JSON at Info level.
- **gohttp** now writes the daily file like the others. Before, it logged to
  stdout only.

To keep every fallback on stdout, or to switch them to JSON, call
`gologger.SetFallback` once in `main`, before opening clients:

```go
gologger.SetFallback(gologger.SetFileOutput(false), gologger.SetIsProduction(true))
```

Packages that are given a logger are not affected.

### gorabbit encode errors are not retried (v3.2.0)

`Publish` used to retry a message that couldn't be encoded to JSON or
encrypted, waiting between attempts although every attempt failed the same
way. It now returns that error at once, wrapped as `gorabbit: encode
message: ...`.

### Authenticated encryption is opt-in (v3.2.0)

`goencrypt` and `gorabbit` can now encrypt with AES-GCM, which detects
modified messages, instead of AES-CFB, which doesn't. Nothing changes until
you turn it on: the default output is byte-for-byte the old format.

1. Upgrade everything that decrypts (`goencrypt` readers, `gorabbit`
   consumers). The new version reads both formats.
2. Then turn on `goencrypt.WithAEAD()` or `gorabbit.WithAEAD()` where you
   encrypt. Its output starts with `v2:`, which older versions can't read.

`goencrypt.Decrypt` errors now match `goencrypt.ErrInvalidCiphertext` or
`goencrypt.ErrAuthFailed` with `errors.Is`, and their text changed. AES-GCM
becomes the default in the next major version.

### gomail builds messages without gomail.v2 (v3.3.0)

gomail now formats messages with the standard library instead of
`gopkg.in/gomail.v2`. The SMTP conversation is unchanged. What you may
notice:

- An invalid `From` or `To` address, or a missing attachment, is now
  reported by `Send` before it connects, as `gomail: invalid To address ...`
  or `gomail: attachment: ...`.
- Display names that aren't ASCII are encoded properly, and a bare address
  is written as `<ada@example.com>`.
- The deprecated `SendMail` sends the same way as `Mailer.Send`, so it now
  stops after the mailer's timeout (10 seconds).

### Unexpected errors no longer reach the client (next release)

A service that never called `goerror.RegisterGoFiberError` answered an
unexpected error with its full text in `data`. It now gets the same response
as every other service: HTTP 500, `"An unknown error occurred"` instead of
`"Unknown error"`, and `data` set to `null`. The error is still logged. Clients
that read the error text from `data` need the log instead.

## Deprecated in v3

These still work, but each package now has an error-returning `Open`, a
`Ping(ctx)` and a `Close` that fit `goapp.Register`. Move to the new API at
your own pace; the old one stays until a major version.

| Package | Deprecated | Use instead |
|---|---|---|
| gopostgres | `SetupPostgreConnection`, `GetPostgreConnection`, `GoPostgresConnection` | `Register`, `Connection` |
| gopostgres | `SetupPostgreTransaction`, `GetPostgreTransaction`, `GoTransaction`, `GoPostgresTransaction` | `Transaction`, `NewGoPostgresTransaction` |
| gominio | `InitGoMinio`, `GoMinioClient` | `Open` and keep the `*Client` |
| gos3 | `InitGoS3`, `GoS3Client` | `Open` and keep the `*Client` |
| gomail | `Init`, `NewEmail`, `SendMailOption.LoadTemplate`, `SendMail` | `Open`, `Message`, `Mailer.RenderHTMLTemplate`, `Mailer.Send` |
| gomail | `Mailer.RenderTemplate` (v3.2.0) | `Mailer.RenderHTMLTemplate`, which HTML-escapes values (see below) |
| gomail | `WithDialerOptions`, `Mailer.Dialer` (v3.3.0) | `WithSMTPOptions` with `SMTPOptions{TLSConfig, SSL, Auth, LocalName}`; host, port and credentials stay in `GoMailConfig` |
| gorabbit | `New`, `GoRabbit`, `Listen` | `Open`, `*Client`, `Consume` in a `goapp.Background` worker |
| gorabbit | `GoRabbitPublisherOption.RetryDelay` (v3.2.0) | `RetryInterval`, a `time.Duration` (`RetryDelay: 500` becomes `RetryInterval: 500 * time.Millisecond`) |

### Moving from RenderTemplate to RenderHTMLTemplate

`RenderTemplate` uses `text/template` and inserts values as they are.
`RenderHTMLTemplate` uses `html/template`, so a value like `<b>` arrives as
`&lt;b&gt;`. Check these when you switch:

- Values that hold trusted markup must be passed as `template.HTML`.
- Values inside `style="..."` or `href="..."` that `html/template` can't
  prove safe become `ZgotmplZ`. Pass trusted ones as `template.CSS` or
  `template.URL`.
- HTML comments are removed from the output.
- Template names must be relative slash-separated paths inside the template
  root: `../` and absolute paths are rejected.

## Upgrading from v1

Change imports from `github.com/the-lanky/go-utils/...` to `github.com/the-lanky/go-utils/v3/...`, then check these changes and the v2 changes above:

- **Encrypted format** (`gorabbit`, `goencrypt`): each message now carries a random IV in front of the ciphertext. Data and messages encrypted with v1 can't be decrypted by v2 or later, so upgrade every publisher and consumer together.
- **Secret length**: secrets must be exactly 16, 24 or 32 bytes; any other length stops the program at startup. An empty `gorabbit` secret now turns encryption off instead of crashing.
- **S3 bucket name**: `ProjectName` and the bucket argument are joined with `-` (`myproject-images`, not `myprojectimages`).
- **Errors**: Fiber's own errors (404 unknown route, 401, …) now keep their status instead of becoming 500.
- **Logging**: Postgres production query logging is at Warn level; packages given a nil logger no longer replace `gologger.Logger`.
- **Startup checks**: `goredis.New` stops the program if Redis is unreachable.
