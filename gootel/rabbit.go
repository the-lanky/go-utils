package gootel

import (
	"context"
	"fmt"
	"time"

	"github.com/rabbitmq/amqp091-go"
	"github.com/the-lanky/go-utils/v3/gorabbit"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// RabbitHooks returns gorabbit options that carry traces through RabbitMQ:
//
//	client, err := gorabbit.Open(ctx, cfg, log, gootel.RabbitHooks()...)
//
// Publish starts a producer span ("publish order.created") and writes the
// trace context into the message headers with the global propagator. Each
// consumed message continues that trace in a consumer span
// ("process orders"); handlers registered in Queue.Handlers get it in their
// context, with traceId and spanId log fields, so their database and HTTP
// calls join the trace. Handlers in Queue.Topics get no context, but their
// messages are still traced and timed.
//
// Metrics: messaging.client.operation.duration for publishing and
// messaging.process.duration for handling, by topic and outcome. Failed
// publishes and handlers are recorded as span errors.
func RabbitHooks(opts ...Option) []gorabbit.Option {
	publish, consume := rabbitHooks(opts...)
	return []gorabbit.Option{gorabbit.WithPublishHook(publish), gorabbit.WithConsumeHook(consume)}
}

func rabbitHooks(opts ...Option) (gorabbit.PublishHook, gorabbit.ConsumeHook) {
	cfg := config{tracerProvider: otel.GetTracerProvider(), meterProvider: otel.GetMeterProvider()}
	for _, opt := range opts {
		opt(&cfg)
	}
	tracer := cfg.tracerProvider.Tracer(instrumentationName)
	meter := cfg.meterProvider.Meter(instrumentationName)
	buckets := metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10)
	// Instrument errors only happen for invalid names; the no-op instrument
	// returned with them is safe to use.
	publishDuration, _ := meter.Float64Histogram("messaging.client.operation.duration",
		metric.WithUnit("s"), metric.WithDescription("Duration of publishing a message, retries included."), buckets)
	processDuration, _ := meter.Float64Histogram("messaging.process.duration",
		metric.WithUnit("s"), metric.WithDescription("Duration of handling a consumed message."), buckets)

	publish := func(ctx context.Context, topic string, msg *amqp091.Publishing) func(error) {
		attrs := []attribute.KeyValue{
			attribute.String("messaging.system", "rabbitmq"),
			attribute.String("messaging.operation.type", "send"),
			attribute.String("messaging.rabbitmq.destination.routing_key", topic),
		}
		ctx, span := tracer.Start(ctx, "publish "+topic, trace.WithSpanKind(trace.SpanKindProducer),
			trace.WithAttributes(append(attrs, attribute.String("messaging.message.id", msg.MessageId))...))
		if msg.Headers == nil {
			msg.Headers = amqp091.Table{}
		}
		// The global propagator is read here, so one set after RabbitHooks still applies.
		otel.GetTextMapPropagator().Inject(ctx, tableCarrier(msg.Headers))
		start := time.Now()
		return func(err error) {
			publishDuration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(outcomeAttrs(attrs, err)...))
			endSpan(span, err)
		}
	}

	consume := func(ctx context.Context, queue string, msg amqp091.Delivery) (context.Context, func(error)) {
		ctx = otel.GetTextMapPropagator().Extract(ctx, tableCarrier(msg.Headers))
		attrs := []attribute.KeyValue{
			attribute.String("messaging.system", "rabbitmq"),
			attribute.String("messaging.operation.type", "process"),
			attribute.String("messaging.destination.name", queue),
			attribute.String("messaging.rabbitmq.destination.routing_key", msg.RoutingKey),
		}
		ctx, span := tracer.Start(ctx, "process "+queue, trace.WithSpanKind(trace.SpanKindConsumer),
			trace.WithAttributes(append(attrs, attribute.String("messaging.message.id", msg.MessageId))...))
		ctx = WithLogFields(ctx)
		start := time.Now()
		return ctx, func(err error) {
			processDuration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(outcomeAttrs(attrs, err)...))
			endSpan(span, err)
		}
	}

	return publish, consume
}

func outcomeAttrs(attrs []attribute.KeyValue, err error) []attribute.KeyValue {
	if err == nil {
		return attrs
	}
	return append(append([]attribute.KeyValue{}, attrs...), attribute.String("error.type", fmt.Sprintf("%T", err)))
}

func endSpan(span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}

// tableCarrier lets a propagator read and write AMQP headers.
type tableCarrier amqp091.Table

var _ propagation.TextMapCarrier = tableCarrier(nil)

func (c tableCarrier) Get(key string) string {
	value, _ := c[key].(string)
	return value
}

func (c tableCarrier) Set(key, value string) { c[key] = value }

func (c tableCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for key := range c {
		keys = append(keys, key)
	}
	return keys
}
