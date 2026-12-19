# gomigrate

Run embedded PostgreSQL migrations and environment-specific seeds.

`github.com/the-lanky/go-utils/v3/db/gomigrate`

Keep SQL migration pairs under `migrations/` and optional seed pairs under
`seeds/<env>/`. Use UTC timestamp filenames such as
`20261219093000_create_orders.up.sql` and
`20261219093000_create_orders.down.sql`. Embed the directories in the service
binary and pass the filesystem and `pg.SQL()` to `gomigrate.New`.

```go
package example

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
