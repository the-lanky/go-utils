# gootel

OpenTelemetry traces and metrics for go-utils services: incoming HTTP
requests in Fiber and outgoing requests through gohttp, with the trace ID in
your logs.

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
