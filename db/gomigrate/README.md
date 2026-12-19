# gomigrate

Run embedded PostgreSQL migrations and environment-specific seeds.

`github.com/the-lanky/go-utils/v3/db/gomigrate`

Keep SQL migration pairs under `migrations/` and optional seed pairs under
`seeds/<env>/`, in the service repository. Use UTC timestamp file names such
as `20261219093000_create_orders.up.sql` and
`20261219093000_create_orders.down.sql`, and embed the directories in the
binary.

```go
package main

import (
	"context"
	"embed"
	"os"

	"github.com/the-lanky/go-utils/v3/db/gomigrate"
	"github.com/the-lanky/go-utils/v3/db/gopostgres"
	"github.com/the-lanky/go-utils/v3/goapp"
)

//go:embed migrations seeds
var files embed.FS

func run(ctx context.Context, app *goapp.App, pg gopostgres.GoPostgres) error {
	m, err := gomigrate.New(pg.SQL(), files, nil, gomigrate.WithSeedEnv(os.Getenv("APP_ENV")))
	if err != nil {
		return err
	}

	// ./app migrate up | down 2 | status | seed | create add_index ...
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		return gomigrate.RunCLI(ctx, m, os.Args[2:])
	}

	app.OnStart(m.Up) // or run migrations only as a deploy job
	return app.Run()
}
```

> **Note:** `//go:embed migrations seeds` fails to build when a directory is
> missing or empty. Embed only `migrations` until you have seeds.

`gomigrate.New` reads the connection settings from `pg.SQL()` and opens its
own small pool with them, because migrations need one session for the
advisory lock. Your pool is not used or closed.

## CLI

| Command | Effect |
|---|---|
| `up [n]` | apply all pending migrations, or `n` |
| `down [n]` | roll back one migration, or `n` |
| `down all --yes` | roll back everything |
| `to <version>` | migrate up or down to a version |
| `status`, `version` | show the version and dirty flag |
| `force <version>` | record a version without running SQL (dirty repair) |
| `seed`, `seed status` | apply or show seeds for the seed environment |
| `create <name> [--seed]` | write an empty timestamped up/down pair in the configured directory on disk |

Rebuild the service after `create` so the new files are embedded. In
production, run `./app migrate up` as a deployment job or init container.

The same operations are methods: `Up`, `Steps(n)` (negative rolls back),
`Down` (one step), `To(v)`, `Status` (returns `Status{Version, Dirty}`;
version -1 before the first migration), `Version`, `Force(v)`, `Seed` and
`SeedStatus`. `Up` returns nil when there is nothing to apply.

## Safety

- **Several replicas.** A Postgres advisory lock lets one replica migrate at a
  time; the others wait up to `WithLockTimeout` and then see nothing to apply.
- **Cancellation.** Cancelling ctx stops between files; the current file
  finishes.
- **Dirty state.** A failed migration leaves the version dirty, and `Up`
  returns `*gomigrate.DirtyError{Version}`. Inspect and repair the database,
  then run `force <version>` with the version the schema actually matches.
- **Transactions.** Wrap a file with several statements in `BEGIN;` and
  `COMMIT;` so a failure leaves nothing half applied. Statements such as
  `CREATE INDEX CONCURRENTLY` must go in a file without a transaction.

```go
var dirty *gomigrate.DirtyError
if errors.As(err, &dirty) {
	log.Error("database is dirty; repair it, then run: migrate force", zap.Int("version", dirty.Version))
}
```

## Seeds

Seeds live in `seeds/<env>/` and have their own version table
(`schema_seeds`), separate from schema migrations. Make seed SQL idempotent,
for example with `ON CONFLICT DO NOTHING`. Use one seed environment per
database, or give each environment its own table with `WithSeedTable`.

## Options

| Option | Default |
|---|---|
| `WithDir(dir)` | `migrations` |
| `WithTable(name)` | `schema_migrations` |
| `WithSeedDir(dir)` | `seeds` |
| `WithSeedEnv(env)` | none; the seed environment for `Seed`, `SeedStatus` and the CLI (they fail without one) |
| `WithSeedTable(name)` | `schema_seeds` |
| `WithLockTimeout(d)` | 15s (golang-migrate's default); how long to wait for the lock |

Limitation: migrations are SQL only, not Go code. In tests, pass an
`fstest.MapFS` instead of an `embed.FS`.
