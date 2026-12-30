# Notes for coding agents

go-utils is a Go module (`github.com/the-lanky/go-utils/v3`, Go 1.27+) of helpers for Fiber v3 services: logging, HTTP middleware, errors and responses, and clients for Postgres, Redis, RabbitMQ, MinIO, S3 and SMTP. Its purpose is to let a new service start with very little setup.

**Ongoing work:** read [docs/ROADMAP.md](docs/ROADMAP.md) before starting. It lists the planned PRs, their status, the decisions already made with the maintainer, and the open questions. Update it in the same PR whenever you finish a roadmap item or a decision changes.

## Working rules

- **Commit locally only.** Push, open a PR, tag or release only when the maintainer asks for that step.
- **Discuss before building.** The maintainer likes to settle open questions first. Ask about anything marked open in the roadmap before writing code for it.
- **One PR per roadmap item**, on its own `feature/<name>` branch from an up-to-date `origin/main` (run `git fetch` first). Don't add unrelated work to a branch that already has an open PR.
- **Don't break the public API.** Keep old functions as deprecated wrappers (`// Deprecated: use X.`) unless the maintainer agrees to a major version.

## Package conventions

These come from the existing packages (`db/gopostgres`, `goredis`, `goapp`):

- `Open(ctx, cfg, log, opts...) (T, error)` is the main constructor. `New(...)` does the same but calls `log.Fatal`, for startup code.
- Clients have `Ping(ctx) error` and a `Close` method, so `goapp.Register` can health-check and close them.
- The logger is an optional `*zap.Logger`. When it's nil, build one with `gologger.Fallback(component, opts...)` and never replace the global `gologger.Logger`.
- Log through `gologger.FromContext(ctx, log)` so the `requestId` from `gomiddleware.RequestID` is carried along. Use typed zap fields, set `component` with `log.Named("GoX")`, and keep messages short.
- Config structs carry `mapstructure` tags (and `default:"..."` where useful) so `goconfig` and Viper can fill them.
- Errors returned over HTTP go through `goerror.ComposeClientError` and the code dictionary in `fiber/goerror`.
- Each package is optional: a package shouldn't require another one (for example, goapp doesn't import goconfig). Every default must be possible to override or turn off, and the raw underlying object stays reachable.
- Use functional options (`WithX(...) Option`).

## Checks before committing

```sh
gofmt -l .
go build ./... && go vet ./... && go test -race ./...
```

- New code needs unit tests. For a bug fix, add a test that fails without the fix.
- Integration tests skip unless their database is configured (see [Development](docs/DEVELOPMENT.md)).
- Add or update the README in the package directory, and check that its code examples compile.
- Commit messages follow Conventional Commits (`feat(pkg): ...`, `fix: ...`, `docs: ...`).
