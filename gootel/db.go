package gootel

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"gorm.io/gorm"
)

const instrumentationName = "github.com/the-lanky/go-utils/v3/gootel"

// Option configures GORM.
type Option func(*config)

type config struct {
	tracerProvider trace.TracerProvider
	meterProvider  metric.MeterProvider
	queryValues    bool
}

// WithTracerProvider uses tp instead of the global tracer provider.
func WithTracerProvider(tp trace.TracerProvider) Option {
	return func(c *config) { c.tracerProvider = tp }
}

// WithMeterProvider uses mp instead of the global meter provider.
func WithMeterProvider(mp metric.MeterProvider) Option {
	return func(c *config) { c.meterProvider = mp }
}

// WithQueryValues records query values in db.query.text. They are left out
// by default so user data doesn't reach the telemetry backend.
func WithQueryValues() Option {
	return func(c *config) { c.queryValues = true }
}

// GORM traces every query run through db: a client span per statement,
// named after the operation and table ("SELECT orders"), and the
// db.client.operation.duration metric. It also reports the connection pool
// as db.client.connection.count and db.client.connection.max. Call it once,
// before serving:
//
//	pg, err := gopostgres.Open(ctx, prod, cfg, log)
//	err = gootel.GORM(pg.Database())
//
// Spans join the trace in the query's context, so run queries with
// db.WithContext(ctx); gopostgres.Conn and gorepo already do.
//
// db.query.text holds the SQL with its placeholders, without values, unless
// WithQueryValues is passed. gorm.ErrRecordNotFound is not recorded as an
// error. Calling GORM twice on the same db returns an error.
func GORM(db *gorm.DB, opts ...Option) error {
	cfg := config{tracerProvider: otel.GetTracerProvider(), meterProvider: otel.GetMeterProvider()}
	for _, opt := range opts {
		opt(&cfg)
	}
	return db.Use(&gormPlugin{cfg: cfg})
}

type gormPlugin struct {
	cfg      config
	tracer   trace.Tracer
	duration metric.Float64Histogram
}

func (p *gormPlugin) Name() string { return "gootel" }

const spanKey = "gootel:span"

type spanStart struct {
	span  trace.Span
	start time.Time
}

func (p *gormPlugin) Initialize(db *gorm.DB) error {
	p.tracer = p.cfg.tracerProvider.Tracer(instrumentationName)
	meter := p.cfg.meterProvider.Meter(instrumentationName)
	var err error
	p.duration, err = meter.Float64Histogram("db.client.operation.duration",
		metric.WithUnit("s"), metric.WithDescription("Duration of database client operations."),
		metric.WithExplicitBucketBoundaries(0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5, 10))
	if err != nil {
		return err
	}
	if err := registerPoolMetrics(meter, db); err != nil {
		return err
	}

	cb := db.Callback()
	return errors.Join(
		cb.Create().Before("gorm:create").Register("gootel:before_create", p.before),
		cb.Create().After("gorm:create").Register("gootel:after_create", p.after),
		cb.Query().Before("gorm:query").Register("gootel:before_query", p.before),
		cb.Query().After("gorm:query").Register("gootel:after_query", p.after),
		cb.Update().Before("gorm:update").Register("gootel:before_update", p.before),
		cb.Update().After("gorm:update").Register("gootel:after_update", p.after),
		cb.Delete().Before("gorm:delete").Register("gootel:before_delete", p.before),
		cb.Delete().After("gorm:delete").Register("gootel:after_delete", p.after),
		cb.Row().Before("gorm:row").Register("gootel:before_row", p.before),
		cb.Row().After("gorm:row").Register("gootel:after_row", p.after),
		cb.Raw().Before("gorm:raw").Register("gootel:before_raw", p.before),
		cb.Raw().After("gorm:raw").Register("gootel:after_raw", p.after),
	)
}

func statementContext(tx *gorm.DB) context.Context {
	if tx.Statement.Context != nil {
		return tx.Statement.Context
	}
	return context.Background()
}

func (p *gormPlugin) before(tx *gorm.DB) {
	_, span := p.tracer.Start(statementContext(tx), "db", trace.WithSpanKind(trace.SpanKindClient))
	tx.InstanceSet(spanKey, spanStart{span: span, start: time.Now()})
}

func (p *gormPlugin) after(tx *gorm.DB) {
	value, ok := tx.InstanceGet(spanKey)
	if !ok {
		return
	}
	started := value.(spanStart)
	span := started.span
	defer span.End()

	query := tx.Statement.SQL.String()
	if p.cfg.queryValues && query != "" {
		query = tx.Dialector.Explain(query, tx.Statement.Vars...)
	}
	operation := firstWord(query)
	table := tx.Statement.Table

	attrs := []attribute.KeyValue{attribute.String("db.system.name", "postgresql")}
	if operation != "" {
		attrs = append(attrs, attribute.String("db.operation.name", operation))
	}
	if table != "" {
		attrs = append(attrs, attribute.String("db.collection.name", table))
	}
	failed := tx.Error != nil && !errors.Is(tx.Error, gorm.ErrRecordNotFound)
	metricAttrs := attrs
	if failed {
		metricAttrs = append(append([]attribute.KeyValue{}, attrs...), attribute.String("error.type", "_OTHER"))
	}
	p.duration.Record(statementContext(tx), time.Since(started.start).Seconds(), metric.WithAttributes(metricAttrs...))

	if !span.IsRecording() {
		return
	}
	if name := strings.TrimSpace(operation + " " + table); name != "" {
		span.SetName(name)
	}
	span.SetAttributes(attrs...)
	if query != "" {
		span.SetAttributes(attribute.String("db.query.text", query))
	}
	if failed {
		span.RecordError(tx.Error)
		span.SetStatus(codes.Error, tx.Error.Error())
	}
}

// registerPoolMetrics reports the connection pool behind db. A db without
// a *sql.DB, such as one in DryRun mode without a connection, is skipped.
func registerPoolMetrics(meter metric.Meter, db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return nil
	}
	count, err := meter.Int64ObservableUpDownCounter("db.client.connection.count",
		metric.WithUnit("{connection}"), metric.WithDescription("Connections in the pool, by state."))
	if err != nil {
		return err
	}
	maxOpen, err := meter.Int64ObservableUpDownCounter("db.client.connection.max",
		metric.WithUnit("{connection}"), metric.WithDescription("The most open connections allowed."))
	if err != nil {
		return err
	}
	system := attribute.String("db.system.name", "postgresql")
	idle := metric.WithAttributes(system, attribute.String("db.client.connection.state", "idle"))
	used := metric.WithAttributes(system, attribute.String("db.client.connection.state", "used"))
	_, err = meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		stats := sqlDB.Stats()
		o.ObserveInt64(count, int64(stats.Idle), idle)
		o.ObserveInt64(count, int64(stats.InUse), used)
		o.ObserveInt64(maxOpen, int64(stats.MaxOpenConnections), metric.WithAttributes(system))
		return nil
	}, count, maxOpen)
	return err
}

func firstWord(query string) string {
	query = strings.TrimSpace(query)
	if i := strings.IndexAny(query, " \t\n("); i > 0 {
		query = query[:i]
	}
	return strings.ToUpper(query)
}

// Redis traces every command sent through client with go-redis's redisotel,
// and reports the connection pool as db.client.connections.* metrics. Call
// it once, before serving:
//
//	rdb, err := goredis.Open(ctx, cfg, log)
//	err = gootel.Redis(rdb.Client())
//
// Command arguments are left out of spans, so values such as session tokens
// don't reach the telemetry backend; pass redisotel.WithDBStatement(true) to
// record them. opts are passed to redisotel.InstrumentTracing after that
// default. Metrics use the global meter provider; for other metrics options,
// call redisotel.InstrumentMetrics yourself instead.
func Redis(client redis.UniversalClient, opts ...redisotel.TracingOption) error {
	opts = append([]redisotel.TracingOption{redisotel.WithDBStatement(false)}, opts...)
	if err := redisotel.InstrumentTracing(client, opts...); err != nil {
		return err
	}
	return redisotel.InstrumentMetrics(client)
}
