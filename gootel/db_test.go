package gootel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"github.com/the-lanky/go-utils/v3/db/gopostgres"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type order struct {
	ID    uint
	Email string
}

type recorders struct {
	spans  *tracetest.SpanRecorder
	tp     *sdktrace.TracerProvider
	reader *sdkmetric.ManualReader
	mp     *sdkmetric.MeterProvider
}

func newRecorders() recorders {
	spans := tracetest.NewSpanRecorder()
	reader := sdkmetric.NewManualReader()
	return recorders{
		spans:  spans,
		tp:     sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)),
		reader: reader,
		mp:     sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)),
	}
}

func (r recorders) metricNames(t *testing.T) map[string]bool {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			names[m.Name] = true
		}
	}
	return names
}

func attr(s sdktrace.ReadOnlySpan, key string) string {
	for _, kv := range s.Attributes() {
		if string(kv.Key) == key {
			return kv.Value.Emit()
		}
	}
	return ""
}

// dryRunDB runs GORM's callbacks, and so gootel's, without a database.
func dryRunDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: "host=127.0.0.1 port=1 user=x dbname=x sslmode=disable"}),
		// No default transaction: beginning one would try to connect.
		&gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestGORMSpans(t *testing.T) {
	rec := newRecorders()
	db := dryRunDB(t)
	if err := GORM(db, WithTracerProvider(rec.tp), WithMeterProvider(rec.mp)); err != nil {
		t.Fatal(err)
	}
	ctx, parent := rec.tp.Tracer("test").Start(context.Background(), "handler")
	db.WithContext(ctx).Where("email = ?", "ada@example.com").Find(&[]order{})
	db.WithContext(ctx).Create(&order{Email: "bob@example.com"})
	parent.End()

	var spans []sdktrace.ReadOnlySpan
	for _, s := range rec.spans.Ended() {
		if s.Name() != "handler" {
			spans = append(spans, s)
		}
	}
	if len(spans) != 2 {
		t.Fatalf("want 2 query spans, got %d", len(spans))
	}
	sel, ins := spans[0], spans[1]
	if sel.Name() != "SELECT orders" || ins.Name() != "INSERT orders" {
		t.Fatalf("span names = %q, %q", sel.Name(), ins.Name())
	}
	for _, s := range spans {
		if s.Parent().SpanID() != parent.SpanContext().SpanID() {
			t.Errorf("%s should be a child of the handler span", s.Name())
		}
		if attr(s, "db.system.name") != "postgresql" || attr(s, "db.collection.name") != "orders" {
			t.Errorf("%s attributes = %v", s.Name(), s.Attributes())
		}
	}
	text := attr(sel, "db.query.text")
	if !strings.Contains(text, "$1") || strings.Contains(text, "ada@example.com") || strings.Contains(attr(ins, "db.query.text"), "bob@") {
		t.Errorf("query text should keep placeholders and leave out values: %q", text)
	}
	if attr(sel, "db.operation.name") != "SELECT" {
		t.Errorf("db.operation.name = %q", attr(sel, "db.operation.name"))
	}

	names := rec.metricNames(t)
	for _, want := range []string{"db.client.operation.duration", "db.client.connection.count", "db.client.connection.max"} {
		if !names[want] {
			t.Errorf("metric %s not recorded; got %v", want, names)
		}
	}
}

func TestGORMQueryValues(t *testing.T) {
	rec := newRecorders()
	db := dryRunDB(t)
	if err := GORM(db, WithTracerProvider(rec.tp), WithMeterProvider(rec.mp), WithQueryValues()); err != nil {
		t.Fatal(err)
	}
	db.Where("email = ?", "ada@example.com").Find(&[]order{})
	spans := rec.spans.Ended()
	if len(spans) != 1 || !strings.Contains(attr(spans[0], "db.query.text"), "'ada@example.com'") {
		t.Fatalf("WithQueryValues should record values, got %v", spans)
	}
}

func TestGORMTwice(t *testing.T) {
	db := dryRunDB(t)
	if err := GORM(db); err != nil {
		t.Fatal(err)
	}
	if err := GORM(db); err == nil {
		t.Fatal("a second GORM call on the same db should fail")
	}
}

// Integration test against Postgres; see docs/DEVELOPMENT.md.
func TestIntegrationGORM(t *testing.T) {
	url := os.Getenv("GOPOSTGRES_TEST_URL")
	if url == "" {
		t.Skip("GOPOSTGRES_TEST_URL not set")
	}
	ctx := context.Background()
	pg, err := gopostgres.Open(ctx, false, gopostgres.GoPostgresConfiguration{URL: url}, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	db := pg.Database()
	table := fmt.Sprintf("gootel_orders_%d", time.Now().UnixNano())
	if err := db.Exec("CREATE TABLE " + table + " (id serial PRIMARY KEY, email text)").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec("DROP TABLE " + table) })

	rec := newRecorders()
	if err := GORM(db, WithTracerProvider(rec.tp), WithMeterProvider(rec.mp)); err != nil {
		t.Fatal(err)
	}
	if err := db.Table(table).Create(&order{Email: "ada@example.com"}).Error; err != nil {
		t.Fatal(err)
	}
	var missing order
	if err := db.Table(table).First(&missing, 999).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("want ErrRecordNotFound, got %v", err)
	}
	if err := db.Exec("SELECT * FROM gootel_no_such_table").Error; err == nil {
		t.Fatal("want an error for a missing table")
	}

	spans := rec.spans.Ended()
	if len(spans) != 3 {
		t.Fatalf("want 3 spans, got %d", len(spans))
	}
	if spans[0].Name() != "INSERT "+table || spans[0].Status().Code == codes.Error {
		t.Errorf("insert span = %q, status %v", spans[0].Name(), spans[0].Status())
	}
	if spans[1].Name() != "SELECT "+table || spans[1].Status().Code == codes.Error {
		t.Errorf("not found must not be an error: %q, status %v", spans[1].Name(), spans[1].Status())
	}
	if spans[2].Status().Code != codes.Error || len(spans[2].Events()) == 0 {
		t.Errorf("a failed query should record its error: status %v", spans[2].Status())
	}
	if names := rec.metricNames(t); !names["db.client.connection.count"] {
		t.Errorf("pool metrics not recorded; got %v", names)
	}
}

func TestRedisLeavesOutArguments(t *testing.T) {
	for name, tc := range map[string]struct {
		opts []redisotel.TracingOption
		want bool
	}{
		"default":        {nil, false},
		"with statement": {[]redisotel.TracingOption{redisotel.WithDBStatement(true)}, true},
	} {
		t.Run(name, func(t *testing.T) {
			rec := newRecorders()
			// Nothing listens here, so the command fails fast but is still traced.
			client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialTimeout: 100 * time.Millisecond})
			defer client.Close()
			if err := Redis(client, append(tc.opts, redisotel.WithTracerProvider(rec.tp))...); err != nil {
				t.Fatal(err)
			}
			_ = client.Set(context.Background(), "session:1", "secret-token", 0).Err()

			var found bool
			for _, s := range rec.spans.Ended() {
				for _, kv := range s.Attributes() {
					if strings.Contains(kv.Value.Emit(), "secret-token") {
						found = true
					}
				}
			}
			if found != tc.want {
				t.Fatalf("command value in span attributes = %v, want %v", found, tc.want)
			}
		})
	}
}

// Integration test against Redis; see docs/DEVELOPMENT.md.
func TestIntegrationRedis(t *testing.T) {
	url := os.Getenv("GOREDIS_TEST_URL")
	if url == "" {
		t.Skip("GOREDIS_TEST_URL not set")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opts)
	defer client.Close()
	rec := newRecorders()
	if err := Redis(client, redisotel.WithTracerProvider(rec.tp)); err != nil {
		t.Fatal(err)
	}
	ctx, parent := rec.tp.Tracer("test").Start(context.Background(), "handler")
	key := fmt.Sprintf("gootel:%d", time.Now().UnixNano())
	if err := client.Set(ctx, key, "v", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	parent.End()

	for _, s := range rec.spans.Ended() {
		if s.Name() == "set" {
			if s.Parent().SpanID() != parent.SpanContext().SpanID() || s.Status().Code == codes.Error {
				t.Fatalf("set span: parent %v, status %v", s.Parent().SpanID(), s.Status())
			}
			if !hasAttr(s, attribute.String("db.system", "redis")) && !hasAttr(s, attribute.String("db.system.name", "redis")) {
				t.Fatalf("set span attributes = %v", s.Attributes())
			}
			return
		}
	}
	t.Fatal("no span for SET")
}

func hasAttr(s sdktrace.ReadOnlySpan, want attribute.KeyValue) bool {
	for _, kv := range s.Attributes() {
		if kv == want {
			return true
		}
	}
	return false
}
