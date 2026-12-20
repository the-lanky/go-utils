package gopostgres

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

// Integration tests run only when GOPOSTGRES_TEST_URL points at a Postgres
// the tests may create tables in, for example:
//
//	docker run --rm -d -p 55432:5432 -e POSTGRES_PASSWORD='p@ss word' postgres:16
//	GOPOSTGRES_TEST_URL='postgres://postgres:p%40ss%20word@localhost:55432/postgres?sslmode=disable' go test ./db/gopostgres/
func openTestDB(t *testing.T) (GoPostgres, string) {
	t.Helper()
	dsn := os.Getenv("GOPOSTGRES_TEST_URL")
	if dsn == "" {
		t.Skip("GOPOSTGRES_TEST_URL not set")
	}
	pg, err := Open(context.Background(), false, GoPostgresConfiguration{URL: dsn, ApplicationName: "gopostgres-test"}, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	table := fmt.Sprintf("gopostgres_test_%d", time.Now().UnixNano())
	db := pg.Database()
	if err := db.Exec("CREATE TABLE " + table + " (name text PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Exec("DROP TABLE " + table)
		pg.Close()
	})
	return pg, table
}

func names(t *testing.T, db *gorm.DB, table string) []string {
	t.Helper()
	var out []string
	if err := db.Raw("SELECT name FROM " + table + " ORDER BY name").Scan(&out).Error; err != nil {
		t.Fatal(err)
	}
	return out
}

func insert(ctx context.Context, db *gorm.DB, table, name string) error {
	return Conn(ctx, db).Exec("INSERT INTO "+table+" (name) VALUES (?)", name).Error
}

func TestIntegrationPingAndApplicationName(t *testing.T) {
	pg, _ := openTestDB(t)
	if err := pg.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	var app string
	pg.Database().Raw("SHOW application_name").Scan(&app)
	if app != "gopostgres-test" {
		t.Fatalf("application_name = %q", app)
	}
}

func TestIntegrationSearchPath(t *testing.T) {
	admin, _ := openTestDB(t)
	schema := fmt.Sprintf("gopostgres_sp_%d", time.Now().UnixNano())
	db := admin.Database()
	if err := db.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec("DROP SCHEMA " + schema + " CASCADE") })

	pg, err := Open(context.Background(), false, GoPostgresConfiguration{
		URL: os.Getenv("GOPOSTGRES_TEST_URL"), SearchPath: schema + ", public",
		MaximumOpenConnection: 2,
	}, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()

	// An unqualified table lands in the schema.
	if err := pg.Database().Exec("CREATE TABLE widgets (id int)").Error; err != nil {
		t.Fatal(err)
	}
	var found string
	if err := db.Raw("SELECT table_schema FROM information_schema.tables WHERE table_name = 'widgets' AND table_schema = ?", schema).Scan(&found).Error; err != nil || found != schema {
		t.Fatalf("widgets created in %q, want %q (err %v)", found, schema, err)
	}
	// Hold two connections at once so both pool connections are checked.
	ctx := context.Background()
	for range 2 {
		conn, err := pg.SQL().Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		var current string
		if err := conn.QueryRowContext(ctx, "SELECT current_schema()").Scan(&current); err != nil || current != schema {
			t.Fatalf("current_schema() = %q, want %q (err %v)", current, schema, err)
		}
	}
}

func TestIntegrationWithTransaction(t *testing.T) {
	pg, table := openTestDB(t)
	db, ctx := pg.Database(), context.Background()
	tr := NewGoPostgresTransaction(db)

	if err := tr.WithTransaction(ctx, func(tx *gorm.DB) error {
		return tx.Exec("INSERT INTO " + table + " (name) VALUES ('committed')").Error
	}); err != nil {
		t.Fatal(err)
	}

	boom := errors.New("boom")
	if err := tr.WithTransaction(ctx, func(tx *gorm.DB) error {
		tx.Exec("INSERT INTO " + table + " (name) VALUES ('rolled-back')")
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}

	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("panic must be re-raised")
			}
		}()
		tr.WithTransaction(ctx, func(tx *gorm.DB) error {
			tx.Exec("INSERT INTO " + table + " (name) VALUES ('panicked')")
			panic("boom")
		})
	}()

	if got := names(t, db, table); len(got) != 1 || got[0] != "committed" {
		t.Fatalf("rows = %v", got)
	}
}

func TestIntegrationRunPropagatesAndNests(t *testing.T) {
	pg, table := openTestDB(t)
	db := pg.Database()
	tr := NewGoPostgresTransaction(db)

	err := tr.Run(context.Background(), func(ctx context.Context) error {
		if err := insert(ctx, db, table, "outer"); err != nil {
			return err
		}
		// Inside the transaction, Conn sees the uncommitted row...
		var n int64
		Conn(ctx, db).Raw("SELECT count(*) FROM " + table).Scan(&n)
		if n != 1 {
			return fmt.Errorf("inside tx count = %d", n)
		}
		// ...and outside it does not.
		if got := names(t, db, table); len(got) != 0 {
			return fmt.Errorf("outside tx rows = %v", got)
		}

		// A failing nested Run rolls back only its own savepoint.
		_ = tr.Run(ctx, func(ctx context.Context) error {
			insert(ctx, db, table, "inner-failed")
			return errors.New("inner failure")
		})
		// A nested WithTransaction joins the same transaction.
		return tr.WithTransaction(ctx, func(tx *gorm.DB) error {
			return tx.Exec("INSERT INTO " + table + " (name) VALUES ('inner-ok')").Error
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(t, db, table); len(got) != 2 || got[0] != "inner-ok" || got[1] != "outer" {
		t.Fatalf("rows = %v", got)
	}

	// An error from the outer Run rolls everything back.
	_ = tr.Run(context.Background(), func(ctx context.Context) error {
		insert(ctx, db, table, "gone")
		return errors.New("outer failure")
	})
	if got := names(t, db, table); len(got) != 2 {
		t.Fatalf("rows = %v", got)
	}
}

func TestIntegrationWrongPassword(t *testing.T) {
	openTestDB(t) // skips without GOPOSTGRES_TEST_URL
	dsn := os.Getenv("GOPOSTGRES_TEST_URL")
	cfg := GoPostgresConfiguration{URL: dsn}
	// Replace the password with a wrong one.
	if u, err := urlWithPassword(dsn, "wrong"); err == nil {
		cfg.URL = u
	} else {
		t.Skip("GOPOSTGRES_TEST_URL is not a URL")
	}
	if _, err := Open(context.Background(), false, cfg, discardLogger()); err == nil {
		t.Fatal("expected an error for a wrong password")
	}
}

func urlWithPassword(dsn, pw string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil {
		return "", errors.New("not a URL")
	}
	u.User = url.UserPassword(u.User.Username(), pw)
	return u.String(), nil
}

func TestIntegrationFieldsWithSpecialCharacters(t *testing.T) {
	openTestDB(t) // skips without GOPOSTGRES_TEST_URL
	u, err := url.Parse(os.Getenv("GOPOSTGRES_TEST_URL"))
	if err != nil || u.User == nil {
		t.Skip("GOPOSTGRES_TEST_URL is not a URL")
	}
	pw, _ := u.User.Password()
	pg, err := Open(context.Background(), true, GoPostgresConfiguration{
		Host: u.Hostname(), Port: u.Port(), User: u.User.Username(), Password: pw,
		Database: strings.TrimPrefix(u.Path, "/"), SSLMode: u.Query().Get("sslmode"),
		ConnectTimeout: 2 * time.Second,
	}, discardLogger())
	if err != nil {
		t.Fatalf("password %q: %v", pw, err)
	}
	pg.Close()
}
