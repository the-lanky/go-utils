package gootel

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	fiberotel "github.com/gofiber/contrib/v3/otel"
	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/gohttp"
	"github.com/the-lanky/go-utils/v3/gologger"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// TestTraceFlowsThroughFiberAndGohttp sends a request into a Fiber app whose
// handler logs and calls another service through gohttp, and checks that
// one trace covers both, the log entry carries it, and metrics are recorded.
func TestTraceFlowsThroughFiberAndGohttp(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	prop := propagation.TraceContext{}

	var downstreamHeader string
	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downstreamHeader = r.Header.Get("traceparent")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer downstream.Close()

	client, err := gohttp.New(gohttp.Config{BaseURL: downstream.URL}, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	client.HTTP().Transport = Transport(client.HTTP().Transport,
		otelhttp.WithTracerProvider(tp), otelhttp.WithMeterProvider(mp), otelhttp.WithPropagators(prop))

	core, logs := observer.New(zap.InfoLevel)
	log := zap.New(core)

	app := fiber.New()
	app.Use(Middleware(
		fiberotel.WithTracerProvider(tp), fiberotel.WithMeterProvider(mp), fiberotel.WithPropagators(prop),
	)...)
	app.Get("/orders/:id", func(c fiber.Ctx) error {
		gologger.FromContext(c.Context(), log).Info("loading order")
		if _, err := gohttp.GetJSON[map[string]bool](c.Context(), client, "/stock"); err != nil {
			return err
		}
		return c.SendString("ok")
	})

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/orders/7", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}

	ended := spans.Ended()
	var server, outgoing sdktrace.ReadOnlySpan
	for _, s := range ended {
		switch s.SpanKind() {
		case trace.SpanKindServer:
			server = s
		case trace.SpanKindClient:
			outgoing = s
		}
	}
	if server == nil || outgoing == nil {
		t.Fatalf("want a server and a client span, got %d spans", len(ended))
	}
	if server.Name() != "GET /orders/:id" {
		t.Errorf("server span name = %q, want the route", server.Name())
	}
	traceID := server.SpanContext().TraceID()
	if outgoing.SpanContext().TraceID() != traceID || outgoing.Parent().SpanID() != server.SpanContext().SpanID() {
		t.Error("the gohttp span should be a child of the request span")
	}
	if !strings.Contains(downstreamHeader, traceID.String()) {
		t.Errorf("downstream traceparent = %q, want trace %s", downstreamHeader, traceID)
	}

	entries := logs.FilterMessage("loading order").All()
	if len(entries) != 1 {
		t.Fatalf("want 1 log entry, got %d", len(entries))
	}
	fields := entries[0].ContextMap()
	if fields["traceId"] != traceID.String() || fields["spanId"] != server.SpanContext().SpanID().String() {
		t.Errorf("log fields = %v, want traceId %s and the server span's spanId", fields, traceID)
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			names[m.Name] = true
		}
	}
	for _, want := range []string{"http.server.request.duration", "http.client.request.duration"} {
		if !names[want] {
			t.Errorf("metric %s not recorded; got %v", want, names)
		}
	}
}

func TestWithLogFieldsWithoutSpan(t *testing.T) {
	ctx := context.Background()
	if got := WithLogFields(ctx); got != ctx {
		t.Fatal("WithLogFields should return ctx unchanged when it holds no span")
	}
}

func TestTransportDefaultsToDefaultTransport(t *testing.T) {
	if Transport(nil) == nil {
		t.Fatal("Transport(nil) should wrap http.DefaultTransport")
	}
}
