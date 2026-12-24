package gootel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/rabbitmq/amqp091-go"
	"github.com/the-lanky/go-utils/v3/gologger"
	"github.com/the-lanky/go-utils/v3/gorabbit"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// useTraceContext sets the global propagator for one test.
func useTraceContext(t *testing.T) {
	previous := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTextMapPropagator(previous) })
}

// TestRabbitHooksCarryTheTrace runs the hooks the way gorabbit does, with
// the publisher's headers handed to the consumer, and checks that the
// consumer continues the trace.
func TestRabbitHooksCarryTheTrace(t *testing.T) {
	useTraceContext(t)
	rec := newRecorders()
	publish, consume := rabbitHooks(WithTracerProvider(rec.tp), WithMeterProvider(rec.mp))

	ctx, parent := rec.tp.Tracer("test").Start(context.Background(), "handler")
	msg := amqp091.Publishing{MessageId: "m-1", Body: []byte(`{}`)}
	done := publish(ctx, "order.created", &msg)
	if msg.Headers["traceparent"] == nil {
		t.Fatalf("publish hook should write traceparent, headers = %v", msg.Headers)
	}
	done(nil)
	parent.End()

	core, logs := observer.New(zap.InfoLevel)
	delivery := amqp091.Delivery{MessageId: "m-1", RoutingKey: "order.created", Headers: msg.Headers}
	handlerCtx, finish := consume(context.Background(), "orders", delivery)
	gologger.FromContext(handlerCtx, zap.New(core)).Info("handling")
	finish(errors.New("db down"))

	var producer, consumer sdktrace.ReadOnlySpan
	for _, s := range rec.spans.Ended() {
		switch s.SpanKind() {
		case trace.SpanKindProducer:
			producer = s
		case trace.SpanKindConsumer:
			consumer = s
		}
	}
	if producer == nil || consumer == nil {
		t.Fatalf("want a producer and a consumer span, got %v", rec.spans.Ended())
	}
	if producer.Name() != "publish order.created" || consumer.Name() != "process orders" {
		t.Errorf("span names = %q, %q", producer.Name(), consumer.Name())
	}
	traceID := parent.SpanContext().TraceID()
	if producer.Parent().SpanID() != parent.SpanContext().SpanID() {
		t.Error("the producer span should be a child of the caller's span")
	}
	if consumer.SpanContext().TraceID() != traceID || consumer.Parent().SpanID() != producer.SpanContext().SpanID() {
		t.Error("the consumer span should continue the trace from the producer span")
	}
	if trace.SpanContextFromContext(handlerCtx).SpanID() != consumer.SpanContext().SpanID() {
		t.Error("the handler context should hold the consumer span")
	}
	if consumer.Status().Code != codes.Error || attr(consumer, "messaging.rabbitmq.destination.routing_key") != "order.created" {
		t.Errorf("consumer span status %v, attributes %v", consumer.Status(), consumer.Attributes())
	}
	if attr(producer, "messaging.message.id") != "m-1" || attr(producer, "messaging.system") != "rabbitmq" {
		t.Errorf("producer attributes = %v", producer.Attributes())
	}

	entries := logs.All()
	if len(entries) != 1 || entries[0].ContextMap()["traceId"] != traceID.String() {
		t.Errorf("handler log should carry traceId %s, got %v", traceID, entries)
	}

	names := rec.metricNames(t)
	for _, want := range []string{"messaging.client.operation.duration", "messaging.process.duration"} {
		if !names[want] {
			t.Errorf("metric %s not recorded; got %v", want, names)
		}
	}
}

func TestRabbitConsumeWithoutHeaders(t *testing.T) {
	useTraceContext(t)
	rec := newRecorders()
	_, consume := rabbitHooks(WithTracerProvider(rec.tp), WithMeterProvider(rec.mp))
	ctx, finish := consume(context.Background(), "orders", amqp091.Delivery{RoutingKey: "order.created"})
	finish(nil)
	if !trace.SpanContextFromContext(ctx).IsValid() || len(rec.spans.Ended()) != 1 {
		t.Fatal("a message without trace headers should start a new trace")
	}
}

func TestRabbitHooksOptions(t *testing.T) {
	if got := len(RabbitHooks()); got != 2 {
		t.Fatalf("RabbitHooks() returned %d options, want 2", got)
	}
}

// Integration test against RabbitMQ; see docs/DEVELOPMENT.md.
func TestIntegrationRabbit(t *testing.T) {
	url := os.Getenv("GORABBIT_TEST_URL")
	if url == "" {
		t.Skip("GORABBIT_TEST_URL not set")
	}
	useTraceContext(t)
	rec := newRecorders()
	ctx := context.Background()
	opts := append(RabbitHooks(WithTracerProvider(rec.tp), WithMeterProvider(rec.mp)),
		gorabbit.WithURL(url), gorabbit.WithExchange(fmt.Sprintf("gootel-%d", time.Now().UnixNano())), gorabbit.WithManualAck())
	client, err := gorabbit.Open(ctx, gorabbit.GoRabbitConfiguration{}, zap.NewNop(), opts...)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	got := make(chan trace.SpanContext, 1)
	consumeCtx, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		_ = client.ConsumeQueues(consumeCtx, gorabbit.Queue{
			Name: fmt.Sprintf("gootel-orders-%d", time.Now().UnixNano()),
			Handlers: map[string]gorabbit.HandlerFunc{"order.created": func(ctx context.Context, _ amqp091.Delivery) error {
				got <- trace.SpanContextFromContext(ctx)
				return nil
			}},
		})
	})
	defer func() { stop(); wg.Wait() }()
	time.Sleep(500 * time.Millisecond) // let the queue bind

	pubCtx, parent := rec.tp.Tracer("test").Start(ctx, "handler")
	if err := client.Publish(pubCtx, gorabbit.GoRabbitPublisherOption{Topic: "order.created", Message: map[string]int{"id": 1}}); err != nil {
		t.Fatal(err)
	}
	parent.End()
	select {
	case sc := <-got:
		if sc.TraceID() != parent.SpanContext().TraceID() {
			t.Fatalf("handler trace %s, want %s", sc.TraceID(), parent.SpanContext().TraceID())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("message not consumed")
	}
}
