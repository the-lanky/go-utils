# Roadmap: service starter packages

The goal is that a new service's `main.go` is about 30 lines and holds no boilerplate. go-utils already has the infrastructure clients. These packages add what every service still writes by hand around them: config loading, app wiring, health checks, graceful shutdown, request validation, pagination, repositories, migrations, auth and outbound HTTP.

**Design rule: helpers, not a framework.** Each package works on its own, every default can be overridden or turned off, the raw object is always reachable (`app.Fiber()`, `*gorm.DB`, `redis.UniversalClient`, `*http.Client`), and user code stays plain Fiber handlers and GORM. A project can drop any package without rewriting its business logic.

## Status

| # | Item | Status |
|---|---|---|
| 1 | `goconfig` + `goapp` | **Done**: merged in PR #10 |
| 2 | `fiber/gorequest` (validation + request helpers) | **Done**: merged in PR #12 |
| 3 | `db/gorepo` + `db/gomigrate` | **Done**: merged in PR #13 |
| 4 | `fiber/goauth` + `gohttp` | **Done**: merged in PR #14 |
| 5 | Bring gorabbit, gominio, gos3, gomail into line | **Done**: merged in PR #15 |
| 6 | gorabbit manual ack, concurrency and reconnect | **Done**: merged in PR #18 |
| 7 | `gopostgres` `SearchPath` for a fixed set of schemas | **Done**: merged in PR #22 |
| F1 | gorabbit publish properties | **Done**: merged in PR #26 |
| F6 | Remove empty placeholder packages | **Done**: merged in PR #28 |
| F5 | Nil-logger fallbacks: `gologger.Fallback` + `SetFallback` | **Done**: merged in PR #30 |
| F4 | gomail `RenderHTMLTemplate`, embedded templates, layouts, funcs, cache | **Done**: merged in PR #32 |
| F2 | gorabbit `RetryInterval`, `WithPublishTimeout`, no retry on encode errors | **Done**: merged in PR #34 |
| F3 | Opt-in AES-GCM (`WithAEAD`) in goencrypt and gorabbit | **Done**: merged in PR #36 |
| N2 | Dependency refresh and monthly Dependabot | **Done**: merged in PR #40 |
| N6 | MinIO and Mailpit integration tests for gominio, gos3 and gomail | **Done**: merged in PR #43 |
| N3 | gomail builds messages with the standard library; `WithSMTPOptions`; `Text`, `Cc`, `Bcc`, `ReplyTo`, `Inline` | **Done**: merged in PRs #45 and #46 |
| N4 | `gostorage.Bucket` for gominio and gos3: put, get, stat, delete, list, presign | **Done**: merged in PR #48 |
| N7 | v4 plan written down (no code; no date) | **Done**: merged in PR #50 |
| N5 | `gootel`: OpenTelemetry traces and metrics for Fiber, gohttp, GORM, Redis and RabbitMQ | Parts 1 and 2 merged in PRs #52 and #53; part 3 in review: PR #54 |

Update this table in the PR that changes it.

---

## 1. `goconfig` + `goapp` (merged, PR #10)

Done. See the [goconfig guide](../goconfig/README.md) and [goapp guide](../goapp/README.md). In short:
- `goconfig.Load[T]` reads, each source overriding the one before: `default` tags, then `config.yaml`, then `.env`, then environment variables. Env names are the `mapstructure` path in upper snake case (`db.sslMode` reads `DB_SSL_MODE`), with an optional prefix. Fields tagged `required:"true"` are reported together in one `MissingError`.
- `goapp.New` gives a Fiber app with recover, `/healthz`, `/readyz`, RequestID and HttpLogger. On top of that come `Register`, `Background`, `OnStart` and `OnShutdown`.
- Graceful shutdown runs in this order: readiness turns 503, then an optional delay, then HTTP drains, then workers stop, then hooks run, then resources close in reverse. Everything after the delay shares one timeout.
- Connections that never sent a request are closed on shutdown, because fasthttp would otherwise wait on them.

## 2. `fiber/gorequest` (merged, PR #12)

- Dependency: `github.com/go-ozzo/ozzo-validation/v4` plus its `is` rules. **Decided:** ozzo-validation, not go-playground/validator.
- `gorequest.Bind[T any](c fiber.Ctx) (T, error)` binds the body, then query, then params (Fiber v3 `c.Bind()`). If `T` implements `validation.ValidatableWithContext` or `validation.Validatable`, it is validated with `c.Context()`.
- A failed check returns the new `goerror.VALIDATION_ERROR`, answered as **422**, with the field errors in `data`. Field keys use JSON tag names. A bind or parse error returns `goerror.BAD_REQUEST`, answered as 400. Both codes go in the default dictionary in `fiber/goerror/error_dictionaries.go`.
- `gorequest.Page(c) PageQuery{Page, PerPage, Offset, Sort []SortField}` parses `page` and `perPage` (default 10, max 100) and `sort=-createdAt,name`. `WithAllowedSort(...)` limits which fields can be sorted on. A `PageQuery` feeds straight into `goresponse.CreateMeta`.
- **Decided:** HTTP 422 `data` uses nested objects and arrays that mirror the request body (`{"email":"...","items":[{"qty":"..."}]}`). Valid array elements use `null` placeholders to preserve indices.
- Tests: Fiber `app.Test` cases for an invalid body (422 with field errors), malformed JSON (400), and page defaults, the cap and the sort allowlist.

## 3. `db/gorepo` + `db/gomigrate` (merged, PR #13)

**gorepo**
- `gorepo.New[T](db *gorm.DB) *Repository[T]` provides `Find(ctx, id)`, `First`, `List`, `Paginate(ctx, PageQuery, scopes...) ([]T, int64, error)`, `Create`, `Update`, `Updates(ctx, id, map)`, `Delete`, `Exists` and `Count`.
- Every method uses `gopostgres.Conn(ctx, db)`, so it joins the ctx transaction on its own.
- `gorm.ErrRecordNotFound` is mapped to `gorepo.ErrNotFound`, which still matches the GORM error with `errors.Is`.
- Scopes are `func(*gorm.DB) *gorm.DB`. Built-in ones: `Where`, `OrderBy` (from `PageQuery.Sort`, limited to allowed fields) and `Preload`.
- To extend it, embed `Repository[T]` in your own repository struct.

**gomigrate.** Decided: **golang-migrate v4** (not goose), with **timestamp** file names and **separate seeds**, runnable **both** as a CLI command and at startup.
- Uses `source/iofs` for embedded files and the `database/pgx/v5` driver through `WithInstance`, with a dedicated pool configured from `pg.SQL()`. The service retains ownership of its pool.
- Files live in the service repo, embedded into the binary:
  - `migrations/<UTC timestamp>_<name>.up.sql` and `.down.sql`
  - `seeds/<env>/...`
- API: `gomigrate.New(sqlDB, fs, log, WithDir, WithSeedDir, WithTable, WithLockTimeout)`, then `Up`, `Steps(n)`, `Down` (only one step, never everything), `To(v)`, `Status`, `Version`, `Force(v)`, `Seed` and `SeedStatus`.
  - `Up` returns nil when there's nothing to apply (`ErrNoChange` is swallowed).
  - Cancelling ctx triggers `GracefulStop`.
  - A zap adapter logs each migration.
- With several replicas, the pgx driver takes a Postgres advisory lock, so only one runs the migrations.
- Dirty state: `Up` returns `*DirtyError{Version}`, which tells the user to fix the file and run `migrate force <v>`. The README should recommend wrapping a file with several statements in `BEGIN; ... COMMIT;`, except for things like `CREATE INDEX CONCURRENTLY`.
- Seeds have their own version table (`schema_seeds`) and a folder per environment. Use `WithSeedEnv` to select the CLI environment. Seed SQL should be idempotent (`ON CONFLICT DO NOTHING`).
- `gomigrate.RunCLI(ctx, m, args)` supports:
  - `up [n]`
  - `down [n]` (default 1; `down all` needs `--yes`)
  - `to <v>`, `status`, `version`, `force <v>`
  - `seed`, `seed status`
  - `create <name> [--seed]`, which writes an empty timestamped up/down pair on disk
- Running at startup uses goapp `OnStart`. In production, run `./app migrate up` as a Kubernetes Job or initContainer.
- Limitation: no Go-code migrations.
- Tests: integration tests against Postgres with an `fstest.MapFS`, skipped when Postgres isn't available. They cover up, status and down, no-change, dirty state and force recovery, concurrent `Up` (each migration applied once), seeds in their own table, and CLI parsing and `create`.

## 4. `fiber/goauth` + `gohttp` (merged, PR #14)

**goauth** (`golang-jwt/jwt/v5`)
- `goauth.JWT(cfg)` returns a Fiber handler and a configuration error. The config has `Secret` or `PublicKey`, an `Algorithms` allowlist, `Issuer`, `Audience`, `Leeway`, `TokenLookup` (header, cookie or query) and a `Claims` factory. It defaults to a Bearer header and requires expiration unless `AllowMissingExpiration` is set.
- A bad or missing token returns `fiber.ErrUnauthorized`.
- `Claims[T](c)` and `ClaimsFrom[T](ctx)` read the claims. The subject is added to the log fields as `userId`.
- `Sign(claims, cfg)` issues tokens with an explicit algorithm and signing key. `RequireRoles(...)` requires every listed role.

**gohttp** (outbound)
- `gohttp.New(cfg, log)` sets a base URL, timeout, default headers and retries. `Do` accepts standard HTTP requests and `HTTP()` exposes the underlying client.
- Retries use exponential backoff with jitter. They apply to idempotent methods only, unless `RetryNonIdempotent` is set, and only on 5xx, on 429 (honouring `Retry-After`) or on network errors.
- Forwards `X-Request-ID` from ctx and logs each attempt through zap with URL redaction from gologger.
- `GetJSON[T]` and `PostJSON[Req, Res]` return `*StatusError` on a non-2xx status, with the status code and up to 64 KiB of the response body.

## 5. Bring the older packages into line (merged, PR #15)

Decided: yes, without breaking changes. The old API stays as deprecated wrappers.
- Each package has an error-returning `Open`, `Ping(ctx)`, `Close`, and context-aware network calls. Clients register directly with `goapp.Register`.
- **gominio**: `Ping` uses `BucketExists`. `InitGoMinio` and `GoMinioClient` become deprecated.
- **gos3**: `Ping` uses `HeadBucket` with a configurable health bucket. `GetFile` returns a stream and `PresignGet` generates a download URL. `InitGoS3` and `GoS3Client` are deprecated.
- **gomail**: `Open(cfg) (*Mailer, error)` and `mailer.Send(ctx, Message)` replace the globals. `Ping` dials SMTP and sends `NOOP`. Each operation owns its connection.
- **gorabbit**: `Open` returns a client with `Close() error`. `Consume(ctx, consumers) error` uses a dedicated connection and stops on context cancellation, so it fits `goapp.Background`. The legacy `New` still returns `GoRabbit` with `Close()`.
- Follow-ups after this item: gorabbit auto-ack and reconnect (now item 6).

## Small API additions (merged, PR #17)

Additive changes found while reviewing the package guides; nothing existing changed.
- `goresponse.Meta(page, perPage int, total int64)`: takes gorepo's `int64` count directly. `CreateMeta` now calls it. It is a package function, not a new interface method, so implementations of `GoResponseClient` keep compiling.
- `gorabbit.WithExchange(name)`: the topic exchange is no longer fixed to `"exchange"` (that stays the default). Open rejects an empty name.
- `gominio.Client.GetObject(ctx, location, key)`: streams an object, like gos3's `GetFile`, instead of writing a temp file.

## 6. gorabbit manual ack, concurrency and reconnect (merged, PR #18)

Decided with the maintainer (2026-12-19). Everything is additive except reconnect, which is on by default.
- **Manual ack is opt-in:** `WithManualAck()`. Without it, deliveries stay auto-acked as before.
- **Settling** (manual ack only):
  - Success acks the message.
  - A handler error or panic nacks it with requeue the first time. When the redelivered message fails again, it is rejected without requeue, so it goes to the dead-letter exchange if there is one.
  - An unknown topic or a decrypt failure is rejected at once.
- **Prefetch:** `WithPrefetch(n)`, default 10, applied per consumer when manual ack is on. The value used is at least the queue's concurrency.
- **Dead letter is opt-in:** `WithDeadLetter()` declares a direct exchange `<exchange>.dlx` and, per queue, `<queue>.dlq`. It sets `x-dead-letter-exchange` and `x-dead-letter-routing-key` on the queue. RabbitMQ refuses to redeclare an existing queue with different arguments, so enabling it on a live queue needs that queue deleted or migrated first.
- **Per-queue concurrency:** a new `Queue{Name, Topics, Concurrency}` and `Client.ConsumeQueues(ctx, ...Queue)`. `Consume(ctx, GoRabbitConsumerMessages)` stays and uses `Concurrency` 1. Above 1, messages in a queue can be handled out of order.
- **Reconnect is on by default; turn it off with `WithoutReconnect()`.**
  - Consumer: if the first session fails to start, `Consume` still returns the error, because that usually means bad config. Once a session has run, a dropped connection is redialed with exponential backoff (1s to 30s) and resubscribed, instead of returning an error.
  - Publisher: the publishing connection or channel reopens on the next `Publish` or `Ping`, but never after `Close`.
- **Graceful shutdown:** on cancellation, workers stop taking deliveries, finish and ack the message in hand, and only then is the consumer connection closed. Prefetched but unhandled messages return to the queue.

## 7. `gopostgres` `SearchPath` (merged, PR #22)

Decided with the maintainer (2026-12-20): support a fixed set of schemas in one database, not a schema per tenant chosen per request.
- New `GoPostgresConfiguration.SearchPath` (`searchPath`), sent as `search_path` on every connection, whether the config uses `URL` or the separate fields. A `search_path` already in `URL` wins.
- Pattern: one pool per schema, each registered by name. A transaction can't span two pools.
- Not built: a per-request tenant helper (`SET LOCAL search_path` inside `Run`). Revisit if a service needs schema-per-tenant.

## Follow-ups (open: discuss before building)

Found while reviewing the package guides and the codebase. Each would be its own PR. All were checked against the code on 2026-12-20 and still apply. Refer to them by ID (F1, F2, ...) and move one into the Status table when it's decided.

| ID | Item | Breaking? | Status |
|---|---|---|---|
| F1 | gorabbit publish properties | No | **Done** (PR #26) |
| F2 | gorabbit `RetryDelay` type | No (new field; old one deprecated) | **Done** (PR #34) |
| F3 | Authenticated encryption (AES-GCM) | No (opt-in; default in v4) | **Done** (PR #36) |
| F4 | gomail HTML-escaped templates | No (new method; old one deprecated) | **Done** (PR #32) |
| F5 | Nil-logger defaults | Small behaviour change | **Done** (PR #30) |
| F6 | Empty placeholder packages | No | **Done** (PR #28) |

**Suggested order:**
1. F1 and F6: small and safe.
2. F5 and F4: behaviour changes that can be opt-in.
3. F2: needs an API decision.
4. F3: needs a migration plan.

### F1. gorabbit publish properties (merged, PR #26)

`GoRabbitPublisherOption.UserId` and `AppId` were ignored, and messages went out as `text/plain` although the body is JSON.

Decided with the maintainer (2026-12-20):
- `ContentType` is `application/json` for a plain body. An encrypted body is base64 text, so it keeps `text/plain`.
- `AppId` is sent. The new `WithAppID(name)` sets a default for messages that leave it empty.
- `UserId` is passed through and documented. RabbitMQ accepts it only when it equals the connected user. Otherwise the broker drops the message and closes the channel, and `Publish` still returns nil because it doesn't use publisher confirms. The next publish reopens the channel. Checking it before publishing was rejected, because the username can be hidden in a URL.

### F2. gorabbit `RetryDelay` (merged, PR #34)

`RetryDelay` was an `int` in milliseconds, and `Retries` counts the first attempt (gohttp's doesn't). Publish also retried messages that could never be encoded, and all attempts shared a fixed 10 second limit.

Decided with the maintainer (2026-12-21):
- New `GoRabbitPublisherOption.RetryInterval time.Duration`: the same fixed wait as before (default 2s), named like gopostgres's `RetryInterval`. `RetryDelay` is deprecated and still works; `RetryInterval` wins when both are set. Exponential backoff was not chosen.
- `Retries` keeps its meaning (total attempts, like gopostgres) and is documented on the field.
- A JSON or encryption error is returned at once instead of being retried.
- New `WithPublishTimeout(d)` on `Open`: the limit for all attempts of one `Publish`. Default 10s; `0` leaves only the caller's context.

### F3. Authenticated encryption (merged, PR #36)

goencrypt and gorabbit use AES-CFB without authentication (`goencrypt/goencrypt.go`, `gorabbit/gorabbit.go`). Tampered ciphertext decrypts to garbage instead of failing.
Decided with the maintainer (2026-12-21):
- AES-GCM output is the text prefix `v2:` followed by base64(nonce | ciphertext | tag). A colon never occurs in base64, so it can't clash with the unmarked AES-CFB format (a prefix byte inside the base64 would match about 1 in 256 old messages).
- `Decrypt` always reads both formats. Encrypting with AES-GCM is opt-in in v3 (`goencrypt.WithAEAD()`, `gorabbit.WithAEAD()`) and becomes the default in v4. Without the option the output is byte-for-byte the old format.
- gorabbit uses the public goencrypt package instead of its own copy. `gorabbit.WithAEAD()` without a `Secret` makes `Open` fail.
- New sentinel errors `goencrypt.ErrInvalidCiphertext` and `goencrypt.ErrAuthFailed` for `errors.Is`.
- `goencrypt.New` gains variadic options (`New(secret, opts ...Option)`). Existing calls compile unchanged.

### F4. gomail templates (merged, PR #32)

`RenderTemplate` used `text/template` (`gomail/mail.go`), so values were not HTML-escaped, although every message body is sent as HTML. It also re-read the file on every call, read only from disk, and parsed a single file.

Decided with the maintainer (2026-12-21):
- New `Mailer.RenderHTMLTemplate(name, data)` on `html/template`. `RenderTemplate` is deprecated but unchanged (and so is the legacy `LoadTemplate`). It can be removed in the next major.
- New `Open` options, used only by `RenderHTMLTemplate`:
  - `WithTemplateFS(fsys)` reads from an `fs.FS` such as `embed.FS`. A non-empty `RootTemplate` is a directory inside it. Without the option, templates come from the `RootTemplate` directory on disk.
  - `WithTemplateLayouts(globs...)`: layout and partial files parsed with every page, before the page, so the page's `{{define}}` blocks win. The page is executed.
  - `WithTemplateFuncs(FuncMap)`.
  - `WithTemplateCache()`: parse once and reuse. **Off by default**, so template edits show up without a restart.
- Template names must be clean relative paths (`fs.ValidPath`).

### F5. Nil-logger defaults (merged, PR #30)

A package given a nil logger called `gologger.NewLogger`, which writes to `logs/` by default. In containers that is a surprising side effect. The fallbacks also disagreed: goredis forced production JSON, gohttp turned files off, and the rest used development defaults.

Decided with the maintainer (2026-12-21):
- **Opt-in, not a fix.** By default, fallbacks keep writing the daily file. The new `gologger.SetFallback(opts...)`, called once in `main`, configures them, for example `SetFileOutput(false)`.
- **One rule for every fallback**, goapp included. All 13 call sites use `gologger.Fallback(component, opts...)`. Options apply in this order, last wins: the `NewLogger` defaults, `serviceName` set to the component, the package's config-driven settings (goapp `cfg.Env`, gopostgres `isProduction`), then the `SetFallback` options.
- Two behaviour changes, listed in UPGRADING: goredis no longer forces production JSON, and gohttp writes the file like the others.
- `gologger.New`/`NewLogger` keep their defaults and the global `Logger` is never replaced.

### F6. Empty placeholder packages (merged, PR #28)

`constant/`, `db/gomongo/` and `gostringy/` contained only a `.gitkeep`, and nothing referenced them. They suggested packages that don't exist.

Decided with the maintainer (2026-12-20): remove all three. A MongoDB client or any other package can come back later as its own roadmap item, designed to the package conventions.

## Next candidates (accepted: discuss each before building)

Collected on 2026-12-22, after v3.2.0. Refer to them by ID (N2, N3, ...) and move one into the Status table once its open questions are settled.

Accepted by the maintainer (2026-12-22): N2 to N7. N1 (CI on GitHub Actions) was dropped: not needed.

| ID | Item | Breaking? | Size |
|---|---|---|---|
| N2 | Dependency refresh and Dependabot | No | S |
| N3 | gomail: replace `gopkg.in/gomail.v2` | No (internal) | M |
| N4 | Storage parity for gominio and gos3 | No (new methods) | M |
| N5 | Observability: tracing and metrics | No (opt-in) | L |
| N6 | MinIO and SMTP integration tests | No | S |
| N7 | v4 plan: what the next major removes and changes | Yes, in v4 only | S (doc) |

### N2. Dependency refresh (merged, PR #40)

Direct dependencies with newer versions on 2026-12-22: gorm 1.25.12 → 1.31.2, gorm postgres driver 1.5.11 → 1.6.3, golang-migrate 4.17.1 → 4.20.1, minio-go 7.0.84 → 7.4.1, aws s3 manager 1.17.52 → 1.23.41, ozzo-validation 4.3.0 → 4.7.0, mapstructure 2.4.0 → 2.6.0.

Decided with the maintainer (2026-12-22):
- All seven updates in one PR. Every unit test and the Postgres integration tests (gopostgres, gorepo, gomigrate) pass on the new versions without code changes.
- `feature/s3/manager` is deprecated in favour of `feature/s3/transfermanager`, which is still pre-1.0. gos3 moves to the last manager release for now, and switches once transfermanager reaches v1 (possibly with N4).
- Dependabot (`.github/dependabot.yml`) opens one grouped PR a month for all Go modules. Security updates are turned on in the repository settings.

### N3. gomail SMTP library (merged, PRs #45 and #46)

gomail built and sent messages with `gopkg.in/gomail.v2`, whose last release is from 2016 and which is no longer maintained. The SMTP conversation already used `net/smtp`; gomail.v2 formatted the message, ran the deprecated `SendMail`, and its `Dialer` type appears in two public functions.

Decided with the maintainer (2026-12-23):
- Messages are built with the standard library (`mime`, `mime/multipart`, `mime/quotedprintable`, `net/mail`), with no new dependency. The Mailpit tests from N6 check the result.
- New `SMTPOptions{TLSConfig, SSL, Auth, LocalName}` and `WithSMTPOptions`. `WithDialerOptions` and `Mailer.Dialer()` are deprecated wrappers, so gomail.v2 stays imported only for them until v4 (see N7).
- Two PRs. First a straight swap with no new features, then new message fields: a plain-text alternative (`Message.Text`), `Cc`, `Bcc`, `ReplyTo` and inline images.
- Part 2: `Text` makes a `multipart/alternative`, `Inline` a `multipart/related`, and both nest inside `multipart/mixed` when there are attachments. Bcc goes on the SMTP envelope only. An inline image's Content-ID is its file name, so the name is limited to letters, digits and `. _ -`. A message now needs a recipient in any of `To`, `Cc` or `Bcc`, not necessarily `To`.

### N4. Storage parity (merged, PR #48)

gos3 had `PresignGet`; gominio didn't. Neither had delete, stat, list or presigned upload, so services reached for the raw client for common tasks.

Decided with the maintainer (2026-12-24):
- New stdlib-only package `gostorage` with a `Bucket` interface: `Put` (from an `io.Reader`, size `-1` when unknown), `Get`, `Stat`, `Delete`, `List` (an `iter.Seq2` that pages as it goes), `PresignGet` and `PresignPut`. `ErrNotFound` matches missing objects with `errors.Is` and keeps the SDK error.
- Each client returns a bucket handle, `Bucket(name)`, and the methods take only a key. gominio uses the name as is (empty means `ProjectName`); gos3 applies its usual `ProjectName`-suffix rule. A shared (bucket, key) signature was rejected: `bucket` means different things in the two packages, and the methods would clash with gos3's existing `PresignGet`. Existing methods are unchanged.
- One conformance suite (`internal/storagetest`) runs against both clients in the MinIO integration tests.
- gos3's upload manager stays until `feature/s3/transfermanager` reaches v1 (v0.6.10 on 2026-12-24). The gos3 `Put` uses the manager too, since a plain `PutObject` can't stream a reader that can't seek over plain HTTP.

### N5. Observability (parts 1 and 2 merged in PRs #52 and #53, part 3 in review, PR #54)

Nothing exported traces or metrics. Logs carried `requestId`, but there were no spans across Fiber, gohttp, GORM, Redis and RabbitMQ.

Decided with the maintainer (2026-12-24):
- OpenTelemetry for traces and metrics, through the API only, so the service picks the backend.
- A new package, `gootel`, in this module. It attaches to what the other packages already expose (`app.Fiber()` middleware, `client.HTTP().Transport`, `*gorm.DB`, `redis.UniversalClient`). The other packages stay free of OpenTelemetry, apart from small OTel-free hooks where one is missing. A service that doesn't import `gootel` compiles no OpenTelemetry code.
- Instrumentation only: `gootel` never sets up the SDK, exporters or propagators. It uses the global providers, and its README says that without a propagator no trace crosses services.
- Three PRs:
  1. The package, incoming HTTP (`Middleware`, wrapping `github.com/gofiber/contrib/v3/otel`, plus `traceId` and `spanId` log fields), outgoing HTTP (`Transport`, wrapping `otelhttp`) and `WithLogFields`.
  2. Postgres and Redis. `gorm.io/plugin/opentelemetry` imports the ClickHouse and MySQL drivers (13 modules, about 66 packages in every service importing `gootel`), so `gootel` has its own small GORM plugin on the OTel API instead (decided 2026-12-24). Redis uses redisotel. Both leave values out of spans by default (`WithQueryValues`, `redisotel.WithDBStatement(true)` to opt in). Part 2 also adds the README's production setup section.
  3. RabbitMQ: trace context in message headers. Decided 2026-12-25:
     - gorabbit gets `HandlerFunc func(ctx, msg) error` and `Queue.Handlers` next to `Topics`, since `ConsumerFunc` has no context; a routing key in both maps is a config error.
     - gorabbit gets OTel-free hooks, `WithPublishHook` (may set headers, told the final result) and `WithConsumeHook` (returns the handler's context, told the outcome), and `gootel.RabbitHooks()` is built on them.
     - v4 gives `ConsumerFunc` a context and merges `Handlers` back into `Topics` (see N7).

### N6. MinIO and SMTP integration tests (merged, PR #43)

gominio, gos3 and gomail had unit tests only (33% unit coverage for gominio).

Decided with the maintainer (2026-12-22):
- One MinIO container covers both gominio and gos3 (`GOMINIO_TEST_URL`, `GOS3_TEST_URL`): Ping, upload, read back, the missing-object error, and gos3's `PresignGet` fetched over HTTP. The official MinIO images can no longer be pulled, so DEVELOPMENT.md uses `chainguard/minio`.
- gomail sends to Mailpit (`GOMAIL_TEST_SMTP`, `GOMAIL_TEST_MAILPIT`) and reads each message back through its HTTP API: Ping, sending with an attachment, and a rendered `RenderHTMLTemplate` body with escaped values.
- The local RabbitMQ container failing to start (`.erlang.cookie: eacces` on Docker Desktop) is out of scope.

The Mailpit test found that every message carried two `Content-Type` headers, which hid attachments. That was fixed separately in PR #42.

### N7. v4 plan (merged, PR #50)

What the next major version changes. Nothing here is built yet, and v4 has no date: it happens when the maintainer decides, and the list can grow until then. Deprecated APIs keep working in v3. The draft upgrade guide is in [UPGRADING](UPGRADING.md#upgrading-from-v3-planned).

Decided with the maintainer (2026-12-24):

**Module.** The import path becomes `github.com/the-lanky/go-utils/v4`.

**Remove the 23 deprecated identifiers.**

| Package | Removed | Replacement (already in v3) |
|---|---|---|
| gopostgres | `GoPostgresConnection`, `SetupPostgreConnection`, `GetPostgreConnection` | `Register`, `Connection` |
| gopostgres | `GoPostgresTransaction`, `SetupPostgreTransaction`, `GetPostgreTransaction`, `GoTransaction` | `Transaction`, `NewGoPostgresTransaction` |
| gomail | `SendMailOption`, `Init`, `NewEmail`, `SendMailOption.LoadTemplate`, `SendMailOption.SendMail` | `Open`, `Message`, `Mailer.RenderHTMLTemplate`, `Mailer.Send` |
| gomail | `Mailer.RenderTemplate` | `Mailer.RenderHTMLTemplate` |
| gomail | `WithDialerOptions`, `Mailer.Dialer` | `WithSMTPOptions` |
| gominio | `GoMinioClient`, `InitGoMinio` | `Open` or `New` |
| gos3 | `GoS3Client`, `InitGoS3` | `Open` or `New` |
| gorabbit | `GoRabbit`, `New` (the legacy client), its `Listen` | `Open`, `*Client`, `Consume` |
| gorabbit | `GoRabbitPublisherOption.RetryDelay` | `RetryInterval` |

Removing gomail's two dialer functions drops the `gopkg.in/gomail.v2` dependency. With `SendMailOption` gone, `gomail.Message` becomes a struct of its own with the same fields.

**One constructor shape.** Every client follows AGENTS.md: `Open(ctx, cfg, log, opts...) (T, error)`, and `New` with the same arguments, which logs fatally instead of returning an error.
- gopostgres: `Open` and `New` lose the `isProduction bool` argument. It only chose the nil-logger fallback's format; `gologger.SetFallback(gologger.SetIsProduction(true))` does that for every package.
- goredis: `New(conf, log, withDebug bool)` becomes `New(ctx, conf, log, opts...)`; use `WithDebug(true)`.
- gorabbit: `New` becomes the fatal form of `Open` and returns `*Client`.
- gomail: `Open(conf, opts...)` becomes `Open(ctx, conf, log, opts...)` (`WithLogger` goes), and gains a `New`.
- gominio and gos3 already fit.

**Storage only through gostorage.** One way to do each thing: `Bucket(name)` replaces
- gominio's `UploadFile`, `GetObject`, `GetFile`, `ExtractFileInfo` and `MExtractFileInfo`;
- gos3's `UploadFile`, `GetFile` and `PresignGet`.

**gorabbit handlers.** `ConsumerFunc` becomes `func(ctx context.Context, msg amqp091.Delivery) error`, so `Queue.Topics` handlers get a context, and `Queue.Handlers` and `HandlerFunc` (added in N5) go. Decided 2026-12-25.

**goencrypt.**
- `New(secret, opts...)` returns `(GoEncrypt, error)` instead of panicking on a bad key length. `MustNew` keeps the panicking form for startup code.
- AES-GCM becomes the default for encrypting, in goencrypt and gorabbit (decided in F3). `Decrypt` keeps reading both formats. A `WithLegacyCFB()` option keeps writing the old format while older readers are still running, and `WithAEAD()` goes.

