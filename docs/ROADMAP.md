# Roadmap: service starter packages

The goal is that a new service's `main.go` is about 30 lines and holds no boilerplate. go-utils already has the infrastructure clients. These packages add what every service still writes by hand around them: config loading, app wiring, health checks, graceful shutdown, request validation, pagination, repositories, migrations, auth and outbound HTTP.

**Design rule: helpers, not a framework.** Each package works on its own, every default can be overridden or turned off, the raw object is always reachable (`app.Fiber()`, `*gorm.DB`, `redis.UniversalClient`, `*http.Client`), and user code stays plain Fiber handlers and GORM. A project can drop any package without rewriting its business logic.

## Status

| # | Item | Status |
|---|---|---|
| 1 | `goconfig` + `goapp` | **Done**: merged in PR #10 |
| 2 | `fiber/gorequest` (validation + request helpers) | **Next**: one open question, see below |
| 3 | `db/gorepo` + `db/gomigrate` | Planned (needs 2) |
| 4 | `fiber/goauth` + `gohttp` | Planned |
| 5 | Bring gorabbit, gominio, gos3, gomail into line | Planned (needs 1) |

Update this table in the PR that changes it.

---

## 1. `goconfig` + `goapp` (merged, PR #10)

Done. See the README sections. In short:
- `goconfig.Load[T]` reads, each source overriding the one before: `default` tags, then `config.yaml`, then `.env`, then environment variables. Env names are the `mapstructure` path in upper snake case (`db.sslMode` reads `DB_SSL_MODE`), with an optional prefix. Fields tagged `required:"true"` are reported together in one `MissingError`.
- `goapp.New` gives a Fiber app with recover, `/healthz`, `/readyz`, RequestID and HttpLogger. On top of that come `Register`, `Background`, `OnStart` and `OnShutdown`.
- Graceful shutdown runs in this order: readiness turns 503, then an optional delay, then HTTP drains, then workers stop, then hooks run, then resources close in reverse. Everything after the delay shares one timeout.
- Connections that never sent a request are closed on shutdown, because fasthttp would otherwise wait on them.

## 2. `fiber/gorequest` (next)

- Dependency: `github.com/go-ozzo/ozzo-validation/v4` plus its `is` rules. **Decided:** ozzo-validation, not go-playground/validator.
- `gorequest.Bind[T any](c fiber.Ctx) (T, error)` binds the body, then query, then params (Fiber v3 `c.Bind()`). If `T` implements `validation.ValidatableWithContext` or `validation.Validatable`, it is validated with `c.Context()`.
- A failed check returns the new `goerror.VALIDATION_ERROR`, answered as **422**, with the field errors in `data`. Field keys use JSON tag names. A bind or parse error returns `goerror.BAD_REQUEST`, answered as 400. Both codes go in the default dictionary in `fiber/goerror/error_dictionaries.go`.
- `gorequest.Page(c) PageQuery{Page, PerPage, Offset, Sort []SortField}` parses `page` and `perPage` (default 10, max 100) and `sort=-createdAt,name`. `WithAllowedSort(...)` limits which fields can be sorted on. A `PageQuery` feeds straight into `goresponse.CreateMeta`.
- **Open question:** should the 422 `data` be a **flat map** (`{"email": "...", "items.0.qty": "..."}`) or **nested objects** that mirror the body? The recommendation is flat, because it's easier to map onto form fields. Confirm with the maintainer before building.
- Tests: Fiber `app.Test` cases for an invalid body (422 with field errors), malformed JSON (400), and page defaults, the cap and the sort allowlist.

## 3. `db/gorepo` + `db/gomigrate`

**gorepo**
- `gorepo.New[T](db *gorm.DB) *Repository[T]` provides `Find(ctx, id)`, `First`, `List`, `Paginate(ctx, PageQuery, scopes...) ([]T, int64, error)`, `Create`, `Update`, `Updates(ctx, id, map)`, `Delete`, `Exists` and `Count`.
- Every method uses `gopostgres.Conn(ctx, db)`, so it joins the ctx transaction on its own.
- `gorm.ErrRecordNotFound` is mapped to `gorepo.ErrNotFound`, which still matches the GORM error with `errors.Is`.
- Scopes are `func(*gorm.DB) *gorm.DB`. Built-in ones: `Where`, `OrderBy` (from `PageQuery.Sort`, limited to allowed fields) and `Preload`.
- To extend it, embed `Repository[T]` in your own repository struct.

**gomigrate.** Decided: **golang-migrate v4** (not goose), with **timestamp** file names and **separate seeds**, runnable **both** as a CLI command and at startup.
- Uses `source/iofs` for embedded files and the `database/pgx/v5` driver through `WithInstance(pg.SQL())`.
- Files live in the service repo, embedded into the binary:
  - `migrations/<UTC timestamp>_<name>.up.sql` and `.down.sql`
  - `seeds/<env>/...`
- API: `gomigrate.New(sqlDB, fs, log, WithDir, WithSeedDir, WithTable, WithLockTimeout)`, then `Up`, `Steps(n)`, `Down` (only one step, never everything), `To(v)`, `Status`, `Version`, `Force(v)`, `Seed` and `SeedStatus`.
  - `Up` returns nil when there's nothing to apply (`ErrNoChange` is swallowed).
  - Cancelling ctx triggers `GracefulStop`.
  - A zap adapter logs each migration.
- With several replicas, the pgx driver takes a Postgres advisory lock, so only one runs the migrations.
- Dirty state: `Up` returns `*DirtyError{Version}`, which tells the user to fix the file and run `migrate force <v>`. The README should recommend wrapping a file with several statements in `BEGIN; ... COMMIT;`, except for things like `CREATE INDEX CONCURRENTLY`.
- Seeds are a second migrate instance with their own table (`schema_seeds`) and a folder per environment. Seed SQL should be idempotent (`ON CONFLICT DO NOTHING`).
- `gomigrate.RunCLI(ctx, m, args)` supports:
  - `up [n]`
  - `down [n]` (default 1; `down all` needs `--yes`)
  - `to <v>`, `status`, `version`, `force <v>`
  - `seed`, `seed status`
  - `create <name> [--seed]`, which writes an empty timestamped up/down pair on disk
- Running at startup: goapp `OnStart` or a `WithMigrations(m, AlsoSeed())` helper. In production, run `./app migrate up` as a Kubernetes Job or initContainer instead.
- Limitation: no Go-code migrations.
- Tests: integration tests against Postgres with an `fstest.MapFS`, skipped when Postgres isn't available. They cover up, status and down, no-change, dirty state and force recovery, concurrent `Up` (each migration applied once), seeds in their own table, and CLI parsing and `create`.

## 4. `fiber/goauth` + `gohttp`

**goauth** (`golang-jwt/jwt/v5`)
- `goauth.JWT(cfg)`. The config has `Secret` or `PublicKey`, an `Algorithms` allowlist, `Issuer`, `Audience`, `Leeway`, `TokenLookup` (header, cookie or query) and a `Claims` factory.
- A bad or missing token returns `fiber.ErrUnauthorized`.
- `Claims[T](c)` and `ClaimsFrom[T](ctx)` read the claims. The subject is added to the log fields as `userId`.
- `Sign(claims, cfg)` issues tokens. `RequireRoles(...)` checks a `roles` claim.

**gohttp** (outbound)
- `gohttp.New(cfg, log)` sets a base URL, timeout, default headers and retries.
- Retries use exponential backoff with jitter. They apply to idempotent methods only, unless `RetryNonIdempotent` is set, and only on 5xx, on 429 (honouring `Retry-After`) or on network errors.
- Forwards `X-Request-ID` from ctx and logs each call through zap with the gologger redaction.
- `GetJSON[T]` and `PostJSON[Req, Res]`. A non-2xx status returns `*StatusError{Status, Body}`.

## 5. Bring the older packages into line

Decided: yes, without breaking changes. The old API stays as deprecated wrappers.
- Each package gets `Open(ctx, cfg, log) (Client, error)`, `Ping(ctx)`, `Close` and calls that take ctx.
- **gominio**: `Ping` uses `BucketExists`. `InitGoMinio` and `GoMinioClient` become deprecated.
- **gos3**: `Ping` uses `HeadBucket`. Also add `GetFile` and `PresignGet`. `InitGoS3` and `GoS3Client` become deprecated.
- **gomail**: `Open(cfg) (*Mailer, error)` and `mailer.Send(ctx, Message)` replace the globals. `Ping` dials SMTP.
- **gorabbit**: `Open` returns errors instead of calling `log.Fatal`. `Consume(ctx, consumers) error` stops when ctx is cancelled, so it fits `goapp.Background`. `Close() error`.
- Follow-ups after this item: gorabbit auto-ack and reconnect.
