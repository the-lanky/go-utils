// Package gootel instruments go-utils services with OpenTelemetry traces and
// metrics. It uses only the OpenTelemetry API and the global providers, so
// the service chooses the SDK, exporter and backend:
//
//	otel.SetTracerProvider(tp)
//	otel.SetMeterProvider(mp)
//	otel.SetTextMapPropagator(propagation.TraceContext{})
//
// Until the service sets them, every helper here is a no-op. Without a
// propagator, no trace context crosses service boundaries.
//
// Other go-utils packages don't import OpenTelemetry. gootel attaches to
// what they already expose, so services that don't import gootel compile no
// OpenTelemetry code.
package gootel

import (
	"context"
	"net/http"

	fiberotel "github.com/gofiber/contrib/v3/otel"
	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/gologger"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
)

// Middleware returns the Fiber handlers that trace incoming requests:
// github.com/gofiber/contrib/v3/otel, which records a server span and the
// standard HTTP server metrics, followed by a handler that adds traceId and
// spanId to the request's log fields. Pass them all to Use:
//
//	app := goapp.New(cfg, log, goapp.WithMiddleware(gootel.Middleware()...))
//	app.Use(gootel.Middleware()...) // a plain Fiber app
//
// opts are passed to the Fiber OpenTelemetry middleware.
func Middleware(opts ...fiberotel.Option) []any {
	return []any{
		fiberotel.Middleware(opts...),
		func(c fiber.Ctx) error {
			c.SetContext(WithLogFields(c.Context()))
			return c.Next()
		},
	}
}

// WithLogFields returns ctx with traceId and spanId log fields for the span
// in ctx, so loggers taken with gologger.FromContext link their entries to
// the trace. It returns ctx unchanged when ctx holds no valid span. Use it
// in code that starts its own spans, such as background workers.
func WithLogFields(ctx context.Context) context.Context {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return ctx
	}
	return gologger.WithFields(ctx,
		zap.String("traceId", sc.TraceID().String()),
		zap.String("spanId", sc.SpanID().String()),
	)
}

// Transport wraps base so that each outgoing request gets a client span,
// the standard HTTP client metrics, and trace context headers. A nil base
// means http.DefaultTransport. With gohttp, wrap the client's transport
// before first use:
//
//	client, err := gohttp.New(cfg, log)
//	client.HTTP().Transport = gootel.Transport(client.HTTP().Transport)
//
// opts are passed to otelhttp.NewTransport.
func Transport(base http.RoundTripper, opts ...otelhttp.Option) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return otelhttp.NewTransport(base, opts...)
}
