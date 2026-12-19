package gomigrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"go.uber.org/zap"
)

func migrationDB(t *testing.T) (context.Context, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("GOPOSTGRES_TEST_URL")
	if dsn == "" {
		t.Skip("GOPOSTGRES_TEST_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	cfg, err := pgx.ParseConfig(dsn)
	check(t, err)
	admin := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { check(t, admin.Close()) })
	schema := pgx.Identifier{fmt.Sprintf("gomigrate_%d", time.Now().UnixNano())}.Sanitize()
	_, err = admin.ExecContext(ctx, "CREATE SCHEMA "+schema)
	check(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		check(t, err)
	})
	cfg.RuntimeParams["search_path"] = schema
	pool := stdlib.OpenDB(*cfg)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { check(t, pool.Close()) })
	return ctx, pool
}

func baseMigrations() fstest.MapFS {
	return fstest.MapFS{
		"migrations/1_orders.up.sql":   {Data: []byte("CREATE TABLE orders (id int PRIMARY KEY)")},
		"migrations/1_orders.down.sql": {Data: []byte("DROP TABLE orders")},
		"migrations/2_first.up.sql":    {Data: []byte("INSERT INTO orders VALUES (1)")},
		"migrations/2_first.down.sql":  {Data: []byte("DELETE FROM orders WHERE id = 1")},
		"seeds/dev/1_dev.up.sql":       {Data: []byte("INSERT INTO orders VALUES (2) ON CONFLICT DO NOTHING")},
		"seeds/dev/1_dev.down.sql":     {Data: []byte("DELETE FROM orders WHERE id = 2")},
	}
}

func TestIntegrationUpDownAndSeeds(t *testing.T) {
	ctx, db := migrationDB(t)
	m, err := New(db, baseMigrations(), zap.NewNop(), WithSeedEnv("dev"), WithTable("custom_migrations"))
	check(t, err)
	requireStatus(t, ctx, m, Status{Version: -1})
	check(t, m.Steps(ctx, 1))
	requireStatus(t, ctx, m, Status{Version: 1})
	check(t, m.To(ctx, 2))
	check(t, m.Up(ctx))
	requireStatus(t, ctx, m, Status{Version: 2})
	check(t, m.Seed(ctx))
	check(t, m.Seed(ctx, "dev"))
	seedStatus, err := m.SeedStatus(ctx)
	check(t, err)
	if seedStatus != (Status{Version: 1}) {
		t.Fatalf("seed status = %+v", seedStatus)
	}
	check(t, m.Down(ctx))
	requireStatus(t, ctx, m, Status{Version: 1})
	var id int
	check(t, db.QueryRowContext(ctx, "SELECT id FROM orders").Scan(&id))
	if id != 2 {
		t.Fatalf("remaining row = %d, want seed row 2", id)
	}
	check(t, db.QueryRowContext(ctx, "SELECT version FROM custom_migrations").Scan(&id))
	if id != 1 {
		t.Fatalf("migration table version = %d, want 1", id)
	}
	check(t, runCLI(ctx, m, []string{"down", "all", "--yes"}, os.Stdout))
	requireStatus(t, ctx, m, Status{Version: -1})
	check(t, db.PingContext(ctx))
}

func TestIntegrationDirtyAndForce(t *testing.T) {
	ctx, db := migrationDB(t)
	files := baseMigrations()
	files["migrations/3_bad.up.sql"] = &fstest.MapFile{Data: []byte("BEGIN; INSERT INTO missing VALUES (3); COMMIT;")}
	m, err := New(db, files, zap.NewNop())
	check(t, err)
	if err := m.Up(ctx); err == nil {
		t.Fatal("invalid migration unexpectedly succeeded")
	}
	requireStatus(t, ctx, m, Status{Version: 3, Dirty: true})
	var dirty *DirtyError
	if err := m.Up(ctx); !errors.As(err, &dirty) || dirty.Version != 3 {
		t.Fatalf("dirty error = %v", err)
	}
	check(t, m.Force(ctx, 2))
	requireStatus(t, ctx, m, Status{Version: 2})
	files["migrations/3_bad.up.sql"] = &fstest.MapFile{Data: []byte("INSERT INTO orders VALUES (3)")}
	check(t, m.Up(ctx))
	requireStatus(t, ctx, m, Status{Version: 3})
}

func TestIntegrationConcurrentUp(t *testing.T) {
	ctx, db := migrationDB(t)
	files := baseMigrations()
	files["migrations/2_first.up.sql"] = &fstest.MapFile{Data: []byte("SELECT pg_sleep(0.15); INSERT INTO orders VALUES (1)")}
	first, err := New(db, files, zap.NewNop())
	check(t, err)
	second, err := New(db, files, zap.NewNop())
	check(t, err)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, m := range []*Migrator{first, second} {
		wg.Go(func() { results <- m.Up(ctx) })
	}
	wg.Wait()
	close(results)
	for err := range results {
		check(t, err)
	}
	var total int
	check(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM orders").Scan(&total))
	if total != 1 {
		t.Fatalf("rows = %d, want 1", total)
	}
	requireStatus(t, ctx, second, Status{Version: 2})
}

func TestIntegrationLockTimeoutAndCancellation(t *testing.T) {
	ctx, db := migrationDB(t)
	files := baseMigrations()
	files["migrations/1_orders.up.sql"] = &fstest.MapFile{Data: []byte("SELECT pg_sleep(0.5); CREATE TABLE orders (id int PRIMARY KEY)")}
	m, err := New(db, files, zap.NewNop())
	check(t, err)
	short, err := New(db, files, zap.NewNop(), WithLockTimeout(30*time.Millisecond))
	check(t, err)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- m.Up(runCtx) }()
	waitForDirty(t, ctx, db)
	if err := short.Up(ctx); !errors.Is(err, migrate.ErrLockTimeout) {
		t.Errorf("competing Up = %v, want lock timeout", err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Up = %v", err)
	}
	requireStatus(t, ctx, m, Status{Version: 1})
	check(t, short.Up(ctx))
	requireStatus(t, ctx, short, Status{Version: 2})
}

func waitForDirty(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("migration never entered dirty state")
		default:
		}
		var dirty bool
		if err := db.QueryRowContext(ctx, "SELECT dirty FROM schema_migrations").Scan(&dirty); err == nil && dirty {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func requireStatus(t *testing.T, ctx context.Context, m *Migrator, want Status) {
	t.Helper()
	status, err := m.Status(ctx)
	check(t, err)
	if status != want {
		t.Fatalf("status = %+v, want %+v", status, want)
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
