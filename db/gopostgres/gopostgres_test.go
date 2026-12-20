package gopostgres

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func discardLogger() *zap.Logger { return zap.NewNop() }

func TestBuildDSNEscapesFields(t *testing.T) {
	dsn, err := buildDSN(GoPostgresConfiguration{
		Host: "db.internal", Port: "6543", User: "app user", Password: "p@ss word'/x",
		Database: "orders", ApplicationName: "orders api", ConnectTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("not a URL: %v", err)
	}
	pw, _ := u.User.Password()
	if u.User.Username() != "app user" || pw != "p@ss word'/x" {
		t.Fatalf("credentials not round-tripped: %q", dsn)
	}
	q := u.Query()
	if u.Host != "db.internal:6543" || u.Path != "/orders" || q.Get("sslmode") != "disable" ||
		q.Get("application_name") != "orders api" || q.Get("connect_timeout") != "3" {
		t.Fatalf("unexpected DSN %q", dsn)
	}
	if got := describeTarget(dsn); got != "app user@db.internal:6543/orders" {
		t.Fatalf("describeTarget = %q", got)
	}
	if strings.Contains(describeTarget(dsn), "p@ss") {
		t.Fatal("password leaked into log target")
	}
}

func TestBuildDSNDefaults(t *testing.T) {
	dsn, _ := buildDSN(GoPostgresConfiguration{})
	if got := describeTarget(dsn); got != "postgres@localhost:5432/postgres" {
		t.Fatalf("describeTarget = %q", got)
	}
}

func TestBuildDSNFromURL(t *testing.T) {
	dsn, _ := buildDSN(GoPostgresConfiguration{
		URL:             "postgres://u:pw@h:1/db?application_name=keep",
		ApplicationName: "ignored", ConnectTimeout: time.Second,
	})
	q, _ := url.Parse(dsn)
	if q.Query().Get("application_name") != "keep" || q.Query().Get("connect_timeout") != "1" {
		t.Fatalf("unexpected DSN %q", dsn)
	}
	if got := describeTarget(dsn); got != "u@h:1/db" {
		t.Fatalf("describeTarget = %q", got)
	}

	kv, _ := buildDSN(GoPostgresConfiguration{URL: "host=h user=u dbname=d", ApplicationName: "it's"})
	if !strings.HasSuffix(kv, ` application_name='it\'s'`) {
		t.Fatalf("unexpected key=value DSN %q", kv)
	}
	if got := describeTarget(kv); got != "u@h:5432/d" {
		t.Fatalf("describeTarget = %q", got)
	}
}

func TestBuildDSNSearchPath(t *testing.T) {
	fields, _ := buildDSN(GoPostgresConfiguration{Database: "app", SearchPath: " billing, public "})
	u, _ := url.Parse(fields)
	if got := u.Query().Get("search_path"); got != "billing, public" {
		t.Fatalf("search_path = %q in %q", got, fields)
	}

	fromURL, _ := buildDSN(GoPostgresConfiguration{URL: "postgres://u@h/db", SearchPath: "billing"})
	u, _ = url.Parse(fromURL)
	if got := u.Query().Get("search_path"); got != "billing" {
		t.Fatalf("search_path = %q in %q", got, fromURL)
	}

	kept, _ := buildDSN(GoPostgresConfiguration{URL: "postgres://u@h/db?search_path=keep", SearchPath: "ignored"})
	u, _ = url.Parse(kept)
	if got := u.Query().Get("search_path"); got != "keep" {
		t.Fatalf("URL search_path overridden: %q", kept)
	}

	kv, _ := buildDSN(GoPostgresConfiguration{URL: "host=h user=u dbname=d", SearchPath: "billing, public"})
	if !strings.HasSuffix(kv, ` search_path='billing, public'`) {
		t.Fatalf("unexpected key=value DSN %q", kv)
	}
	kvKept, _ := buildDSN(GoPostgresConfiguration{URL: "host=h search_path=keep", SearchPath: "ignored"})
	if strings.Contains(kvKept, "ignored") {
		t.Fatalf("key=value search_path overridden: %q", kvKept)
	}

	none, _ := buildDSN(GoPostgresConfiguration{SearchPath: "   "})
	if strings.Contains(none, "search_path") {
		t.Fatalf("blank SearchPath added: %q", none)
	}
}

func TestOpenStopsOnCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	_, err := Open(ctx, false, GoPostgresConfiguration{Port: "1", Retries: 5, RetryInterval: time.Minute}, discardLogger())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("Open did not return promptly")
	}
}

func TestOpenReturnsErrorAfterRetries(t *testing.T) {
	_, err := Open(context.Background(), false, GoPostgresConfiguration{
		Host: "127.0.0.1", Port: "1", Retries: 2, RetryInterval: 10 * time.Millisecond,
	}, discardLogger())
	if err == nil || !strings.Contains(err.Error(), "after 2 attempt(s)") {
		t.Fatalf("err = %v", err)
	}
}

// lazyDB returns a GORM handle that never connects, for code that only
// needs the pool's identity.
func lazyDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.Open("postgres://u@127.0.0.1:1/db"), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			s.Close()
		}
	})
	return db
}

func TestConnUsesTransactionFromContextForSamePoolOnly(t *testing.T) {
	a, b := lazyDB(t), lazyDB(t)
	ctx := context.Background()

	if got := Conn(ctx, a); got.Statement.Context != ctx {
		t.Fatal("Conn must bind ctx")
	}

	poolA, _ := a.DB()
	fakeTx := a.Session(&gorm.Session{})
	fakeTx.Statement.ConnPool = struct{ gorm.ConnPool }{}
	txCtx := context.WithValue(ctx, txKey{poolA}, fakeTx)

	if got := Conn(txCtx, a); got.Statement.ConnPool != fakeTx.Statement.ConnPool {
		t.Fatal("Conn must return the ctx transaction for its own pool")
	}
	if got := Conn(txCtx, b); got.Statement.ConnPool == fakeTx.Statement.ConnPool {
		t.Fatal("Conn must not use another pool's transaction")
	}
}

func TestRegistry(t *testing.T) {
	db := &gorm.DB{}
	Register("primary-test", db)

	if got, err := Connection("primary-test"); err != nil || got != db {
		t.Fatalf("Connection = %v, %v", got, err)
	}
	if tx, err := Transaction("primary-test"); err != nil || tx.(*trx).db != db {
		t.Fatalf("Transaction = %v, %v", tx, err)
	}
	if _, err := Connection("nope"); !errors.Is(err, ErrConnectionNotFound) || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("err = %v", err)
	}
	if _, err := Transaction("nope"); !errors.Is(err, ErrConnectionNotFound) {
		t.Fatalf("err = %v", err)
	}

	// Legacy setup of only one registry still serves both lookups.
	legacy := &gorm.DB{}
	SetupPostgreConnection("legacy-test", legacy)
	if tx, err := Transaction("legacy-test"); err != nil || tx.(*trx).db != legacy {
		t.Fatalf("Transaction(legacy) = %v, %v", tx, err)
	}
}
