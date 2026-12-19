package gomigrate_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing/fstest"

	"github.com/the-lanky/go-utils/v3/db/gomigrate"
	"github.com/the-lanky/go-utils/v3/db/gopostgres"
	"github.com/the-lanky/go-utils/v3/goapp"
)

// In a service, embed the directories instead:
//
//	//go:embed migrations seeds
//	var files embed.FS
var files = fstest.MapFS{
	"migrations/20261219093000_create_orders.up.sql":   {Data: []byte("CREATE TABLE orders (id bigserial PRIMARY KEY);")},
	"migrations/20261219093000_create_orders.down.sql": {Data: []byte("DROP TABLE orders;")},
}

func Example() {
	ctx := context.Background()
	var app *goapp.App           // goapp.New(...)
	var pg gopostgres.GoPostgres // gopostgres.Open(...)

	m, err := gomigrate.New(pg.SQL(), files, nil, gomigrate.WithSeedEnv(os.Getenv("APP_ENV")))
	if err != nil {
		panic(err)
	}

	// ./app migrate up | down 2 | status | seed | create add_index ...
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		if err := gomigrate.RunCLI(ctx, m, os.Args[2:]); err != nil {
			os.Exit(1)
		}
		return
	}

	app.OnStart(m.Up) // or run migrations only as a deploy job
	_ = app.Run()
}

func ExampleDirtyError() {
	var m *gomigrate.Migrator
	err := m.Up(context.Background())

	var dirty *gomigrate.DirtyError
	if errors.As(err, &dirty) {
		// Repair the schema by hand, then record the version it matches:
		// ./app migrate force <version>
		fmt.Println("dirty at", dirty.Version)
	}
}
