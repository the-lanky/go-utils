# gootel

OpenTelemetry traces and metrics for go-utils services: incoming HTTP
requests in Fiber, outgoing requests through gohttp, Postgres queries through
GORM, Redis commands and RabbitMQ messages, with the trace ID in your logs.

`github.com/the-lanky/go-utils/v3/gootel`

```go
package example

import (
	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/gohttp"
	"github.com/the-lanky/go-utils/v3/gootel"
	"go.uber.org/zap"
)

func setup(log *zap.Logger) (*goapp.App, *gohttp.Client, error) {
	app := goapp.New(goapp.Config{Port: 8080}, log,
		goapp.WithMiddleware(gootel.Middleware()...), // server spans and metrics
	)

	stock, err := gohttp.New(gohttp.Config{BaseURL: "http://stock.internal"}, log)
	if err != nil {
		return nil, nil, err
	}
	// Client spans, metrics and trace headers on every outgoing request.
	stock.HTTP().Transport = gootel.Transport(stock.HTTP().Transport)
	return app, stock, nil
}
```

## Set up the SDK first

gootel only instruments. It uses the OpenTelemetry API and the **global**
providers, so your service chooses the SDK, exporter and backend (Jaeger,
Tempo, Prometheus through the OTel exporter, a vendor). Set them up in `main`
before serving:

```go
otel.SetTracerProvider(tracerProvider)
otel.SetMeterProvider(meterProvider)
otel.SetTextMapPropagator(propagation.TraceContext{})
```

- Until you do, every gootel helper is a no-op and costs almost nothing.
- **Without a propagator, no trace crosses service boundaries:** the default
  propagator neither reads nor writes `traceparent` headers.
- Shut the providers down on exit so the last spans are exported, for example
  with `app.OnShutdown`.

Other go-utils packages don't import OpenTelemetry. A service that doesn't
import gootel compiles no OpenTelemetry code.

## Production setup

A typical deployment sends telemetry over OTLP, through an optional
[OpenTelemetry Collector](https://opentelemetry.io/docs/collector/), to a
backend:

```
service (gootel + OTel SDK) ──OTLP──▶ OTel Collector ──▶ backend(s)
```

The Collector batches, samples and adds metadata, and can send to several
backends, so you can change vendor without touching service code. Every
common backend accepts OTLP:

| Option | Traces | Metrics | Good for |
|---|---|---|---|
| `grafana/otel-lgtm` (one Docker image) | Tempo | Prometheus | local development: Grafana with everything wired |
| Jaeger | ✓ | – | simple self-hosted tracing |
| Grafana stack (Tempo, Prometheus or Mimir, Loki) | ✓ | ✓ | self-hosted production |
| SigNoz, Uptrace | ✓ | ✓ | self-hosted, one UI for everything |
| Grafana Cloud, Honeycomb, Datadog, New Relic, Elastic | ✓ | ✓ | managed, priced by volume |

For local development:

```sh
docker run --rm -d -p 3000:3000 -p 4317:4317 -p 4318:4318 grafana/otel-lgtm
# Grafana at http://localhost:3000, OTLP on 4317 (gRPC) and 4318 (HTTP)
```

### SDK setup in main

This needs `go.opentelemetry.io/otel/sdk`, `otel/sdk/metric`, and the OTLP
exporters `otel/exporters/otlp/otlptrace/otlptracegrpc` and
`otel/exporters/otlp/otlpmetric/otlpmetricgrpc`.

```go
package main

import (
	"context"
	"errors"

	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/gootel"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.uber.org/zap"
)

// setupOTel sets the global providers. Exporters, service name and sampling
// come from the standard OTEL_* environment variables.
func setupOTel(ctx context.Context) (shutdown func(context.Context) error, err error) {
	res, err := resource.New(ctx, resource.WithFromEnv(), resource.WithTelemetrySDK(), resource.WithHost())
	if err != nil {
		return nil, err
	}
	traceExp, err := otlptracegrpc.New(ctx)
	if err != nil {
		return nil, err
	}
	metricExp, err := otlpmetricgrpc.New(ctx)
	if err != nil {
		return nil, err
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(traceExp), sdktrace.WithResource(res))
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metricExp)), sdkmetric.WithResource(res))
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	return func(ctx context.Context) error {
		return errors.Join(tp.Shutdown(ctx), mp.Shutdown(ctx))
	}, nil
}

func main() {
	log, _ := zap.NewProduction()
	shutdown, err := setupOTel(context.Background())
	if err != nil {
		log.Fatal("otel setup failed", zap.Error(err))
	}
	app := goapp.New(goapp.Config{Name: "orders", Port: 8080}, log,
		goapp.WithMiddleware(gootel.Middleware()...),
	)
	app.OnShutdown(shutdown) // flush the last spans and metrics on exit
	if err := app.Run(); err != nil {
		log.Fatal("app stopped", zap.Error(err))
	}
}
```

### Configuration

The SDK and exporters read the standard environment variables, so nothing is
hard-coded per environment:

```sh
OTEL_SERVICE_NAME=orders
OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4317
OTEL_RESOURCE_ATTRIBUTES=deployment.environment=production,service.version=1.4.0
OTEL_TRACES_SAMPLER=parentbased_traceidratio
OTEL_TRACES_SAMPLER_ARG=0.1   # keep 10% of traces; 1.0 in development
```

- **Set the propagator in every service.** Without it each service starts its
  own trace and nothing links up.
- **Sample in production.** Tracing every request is costly at volume. A
  `parentbased_*` sampler keeps a trace whole: when the first service keeps
  it, the services it calls keep it too.
- **Skip health checks,** or probes fill your traces:

  ```go
  gootel.Middleware(otel.WithNext(func(c fiber.Ctx) bool { // otel is github.com/gofiber/contrib/v3/otel
  	return c.Path() == "/healthz" || c.Path() == "/readyz"
  }))
  ```

- Request rate, latency and errors per route arrive as
  `http.server.request.duration` and `http.client.request.duration`, ready for
  dashboards and alerts. Logs carry `traceId`, so a log backend such as Loki
  can link entries to their trace.

## Incoming requests

`Middleware(opts...)` returns two Fiber handlers; pass them all with `...`:

1. [`github.com/gofiber/contrib/v3/otel`](https://github.com/gofiber/contrib/tree/main/v3/otel),
   which records a server span named after the route (`GET /orders/:id`) and
   the standard HTTP server metrics, such as `http.server.request.duration`.
   It continues a trace from the caller's `traceparent` header.
2. A handler that adds `traceId` and `spanId` to the request's log fields, so
   every logger taken with `gologger.FromContext(c.Context(), log)` links its
   entries to the trace, next to `requestId`.

`opts` are the Fiber middleware's own options, for example
`otel.WithNext` to skip health checks or `otel.WithTracerProvider` to use a
provider other than the global one.

With goapp, the middleware runs after goapp's defaults, so the access log line
from `gomiddleware.HttpLogger` carries `requestId` but not `traceId`. Entries
your handlers log carry both.

## Outgoing requests

`Transport(base, opts...)` wraps an `http.RoundTripper` with
[`otelhttp`](https://pkg.go.dev/go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp):
a client span per attempt, the standard HTTP client metrics, and trace
headers. A nil `base` means `http.DefaultTransport`.

With gohttp, replace the transport on `client.HTTP()` before first use, as in
the example above. That keeps gohttp's defaults, such as not following
redirects, which a new `http.Client` passed with `WithHTTPClient` would lose.

## Postgres (GORM)

`GORM(db, opts...)` traces every query on a `*gorm.DB`. Call it once, before
serving:

```go
pg, err := gopostgres.Open(ctx, prod, cfg, log)
if err != nil {
	return err
}
if err := gootel.GORM(pg.Database()); err != nil {
	return err
}
```

- One client span per statement, named after the operation and table
  (`SELECT orders`), with `db.system.name`, `db.operation.name`,
  `db.collection.name` and `db.query.text`.
- **Query values are left out:** `db.query.text` holds the SQL with its `$1`
  placeholders, so user data doesn't reach your telemetry backend. Pass
  `gootel.WithQueryValues()` to record values, for example in development.
- `gorm.ErrRecordNotFound` is not an error. Other errors are recorded on the
  span with the database's message (pgx leaves out the `DETAIL` line that can
  hold values).
- Metrics: `db.client.operation.duration`, and the pool as
  `db.client.connection.count` (by idle and used) and
  `db.client.connection.max`.
- Spans join the trace in the query's context, so run queries with
  `db.WithContext(ctx)`. `gopostgres.Conn` and gorepo's `DB(ctx)` already do.
- `WithTracerProvider` and `WithMeterProvider` use providers other than the
  global ones.

gootel has its own small GORM plugin instead of `gorm.io/plugin/opentelemetry`,
which compiles the ClickHouse and MySQL drivers into every service that
imports it.

## Redis

`Redis(client, opts...)` instruments a go-redis client with
[`redisotel`](https://github.com/redis/go-redis/tree/master/extra/redisotel):

```go
rdb, err := goredis.Open(ctx, cfg, log)
if err != nil {
	return err
}
if err := gootel.Redis(rdb.Client()); err != nil {
	return err
}
```

- One client span per command (and per pipeline), plus the pool as
  `db.client.connections.*` metrics.
- **Command arguments are left out,** so values such as session tokens don't
  reach your backend. Pass `redisotel.WithDBStatement(true)` to record them.
- `opts` are redisotel's tracing options. Metrics use the global meter
  provider; for other metrics options call `redisotel.InstrumentMetrics`
  yourself instead.

## RabbitMQ

`RabbitHooks(opts...)` returns gorabbit options that carry a trace from
`Publish` to the handler in another service:

```go
rbt, err := gorabbit.Open(ctx, cfg, log, gootel.RabbitHooks()...)
if err != nil {
	return err
}
err = rbt.ConsumeQueues(ctx, gorabbit.Queue{
	Name: "orders",
	Handlers: map[string]gorabbit.HandlerFunc{
		"order.created": func(ctx context.Context, msg amqp091.Delivery) error {
			return orders.Create(ctx, msg.Body) // joins the publisher's trace
		},
	},
})
```

- `Publish` starts a producer span (`publish order.created`) and writes the
  trace context into the message headers with the global propagator.
- Each consumed message gets a consumer span (`process orders`) that
  continues that trace. Handlers in `Queue.Handlers` receive it in their
  context, with `traceId` and `spanId` log fields, so their database and HTTP
  calls join the trace. Handlers in `Queue.Topics` get no context; their
  messages are still traced and timed.
- Failed publishes (after retries) and failed handlers, including panics and
  messages without a handler, are recorded as span errors.
- Metrics: `messaging.client.operation.duration` for publishing and
  `messaging.process.duration` for handling, by topic and outcome.
- Both services need a propagator set (see
  [Set up the SDK first](#set-up-the-sdk-first)).

## Your own spans

`WithLogFields(ctx)` adds `traceId` and `spanId` for the span in `ctx`.
Call it after starting a span in code that isn't an HTTP handler, such as a
background worker:

```go
ctx, span := otel.Tracer("billing").Start(ctx, "close invoices")
defer span.End()
ctx = gootel.WithLogFields(ctx)
gologger.FromContext(ctx, log).Info("closing invoices") // has traceId
```
