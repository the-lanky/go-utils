package gorabbit

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rabbitmq/amqp091-go"
	"go.uber.org/zap"
)

type hookKey struct{}

func TestHandlerFuncGetsHookContext(t *testing.T) {
	r := newTestRbt()
	var gotQueue string
	var doneErr = errors.New("not called")
	r.settings.consumeHooks = []ConsumeHook{func(ctx context.Context, queue string, msg amqp091.Delivery) (context.Context, func(error)) {
		gotQueue = queue
		return context.WithValue(ctx, hookKey{}, "from hook"), func(err error) { doneErr = err }
	}}
	var seen any
	handlers := Queue{Handlers: map[string]HandlerFunc{
		"order.created": func(ctx context.Context, msg amqp091.Delivery) error {
			seen = ctx.Value(hookKey{})
			return nil
		},
	}}.handlers()

	r.handleDelivery(context.Background(), "orders", handlers, delivery("order.created"))
	if seen != "from hook" {
		t.Fatalf("handler context value = %v, want the hook's", seen)
	}
	if gotQueue != "orders" || doneErr != nil {
		t.Fatalf("hook saw queue %q, done got %v", gotQueue, doneErr)
	}
}

func TestConsumeHookOutcomes(t *testing.T) {
	handlerErr := errors.New("db down")
	topics := map[string]ConsumerFunc{
		"ok":    func(amqp091.Delivery) error { return nil },
		"fail":  func(amqp091.Delivery) error { return handlerErr },
		"panic": func(amqp091.Delivery) error { panic("boom") },
	}
	cases := []struct {
		topic     string
		encrypted bool
		check     func(error) bool
	}{
		{"ok", false, func(err error) bool { return err == nil }},
		{"fail", false, func(err error) bool { return errors.Is(err, handlerErr) }},
		{"panic", false, func(err error) bool { return err != nil && strings.Contains(err.Error(), "panic: boom") }},
		{"unknown", false, func(err error) bool { return err != nil && strings.Contains(err.Error(), "no handler") }},
		{"ok", true, func(err error) bool { return err != nil && strings.Contains(err.Error(), "decrypt") }},
	}
	for _, c := range cases {
		r := newTestRbt()
		r.settings.manualAck = true
		if c.encrypted {
			r.withMessageEncryption = true
			r.cr = initCrypto("0123456789abcdef")
		}
		var got error
		called := false
		r.settings.consumeHooks = []ConsumeHook{func(ctx context.Context, _ string, _ amqp091.Delivery) (context.Context, func(error)) {
			return ctx, func(err error) { called, got = true, err }
		}}
		ack := &fakeAck{}
		msg := delivery(c.topic)
		msg.Acknowledger = ack
		r.handleDelivery(context.Background(), "q", Queue{Topics: topics}.handlers(), msg)
		if !called || !c.check(got) {
			t.Errorf("topic %q encrypted=%v: done called=%v with %v", c.topic, c.encrypted, called, got)
		}
		if len(ack.calls) != 1 {
			t.Errorf("topic %q: the message must still be settled, got %v", c.topic, ack.calls)
		}
	}
}

func TestConsumeHooksRunInOrder(t *testing.T) {
	r := newTestRbt()
	var order []string
	hook := func(name string) ConsumeHook {
		return func(ctx context.Context, _ string, _ amqp091.Delivery) (context.Context, func(error)) {
			if name == "second" && ctx.Value(hookKey{}) != "first" {
				t.Error("the second hook should get the first hook's context")
			}
			order = append(order, "start "+name)
			return context.WithValue(ctx, hookKey{}, name), func(error) { order = append(order, "done "+name) }
		}
	}
	r.settings.consumeHooks = []ConsumeHook{hook("first"), hook("second"),
		func(ctx context.Context, _ string, _ amqp091.Delivery) (context.Context, func(error)) {
			return ctx, nil
		}}
	r.handleDelivery(context.Background(), "q", Queue{Topics: map[string]ConsumerFunc{"t": func(amqp091.Delivery) error { return nil }}}.handlers(), delivery("t"))
	if got := strings.Join(order, ", "); got != "start first, start second, done second, done first" {
		t.Fatalf("order = %s", got)
	}
}

func TestPublishHooks(t *testing.T) {
	lifetime, cancel := context.WithCancel(context.Background())
	cancel() // every attempt fails at once with amqp091.ErrClosed
	r := &Client{log: zap.NewNop(), cr: initCrypto(""), lifetime: lifetime}
	var order []string
	var final error
	r.settings.publishHooks = []PublishHook{
		func(_ context.Context, topic string, msg *amqp091.Publishing) func(error) {
			if topic != "order.created" || msg.MessageId == "" || msg.ContentType != "application/json" {
				t.Errorf("hook got topic %q and %+v", topic, msg)
			}
			msg.Headers = amqp091.Table{"traceparent": "00-abc"}
			order = append(order, "first")
			return func(err error) { final = err; order = append(order, "done first") }
		},
		func(_ context.Context, _ string, msg *amqp091.Publishing) func(error) {
			if msg.Headers["traceparent"] != "00-abc" {
				t.Error("the second hook should see the first hook's headers")
			}
			order = append(order, "second")
			return nil
		},
	}
	err := r.Publish(context.Background(), GoRabbitPublisherOption{Topic: "order.created", Message: map[string]int{"id": 1}, Retries: 2, RetryInterval: time.Millisecond})
	if !errors.Is(err, amqp091.ErrClosed) || !errors.Is(final, amqp091.ErrClosed) {
		t.Fatalf("Publish = %v, done got %v; want amqp091.ErrClosed", err, final)
	}
	if got := strings.Join(order, ", "); got != "first, second, done first" {
		t.Fatalf("order = %s", got)
	}
}

func TestPublishHooksSkipEncodeErrors(t *testing.T) {
	r := newTestRbt()
	called := false
	r.settings.publishHooks = []PublishHook{func(context.Context, string, *amqp091.Publishing) func(error) {
		called = true
		return nil
	}}
	err := r.Publish(context.Background(), GoRabbitPublisherOption{Topic: "t", Message: make(chan int)})
	if err == nil || called {
		t.Fatalf("Publish = %v, hook called = %v; want an encode error before any hook", err, called)
	}
}

func TestValidateQueuesHandlers(t *testing.T) {
	consume := func(amqp091.Delivery) error { return nil }
	handle := func(context.Context, amqp091.Delivery) error { return nil }
	if err := validateQueues([]Queue{{Name: "a", Handlers: map[string]HandlerFunc{"t": handle}}}); err != nil {
		t.Fatalf("Handlers alone should be valid: %v", err)
	}
	err := validateQueues([]Queue{{Name: "a", Topics: map[string]ConsumerFunc{"t": consume}, Handlers: map[string]HandlerFunc{"t": handle}}})
	if err == nil || !strings.Contains(err.Error(), "both Topics and Handlers") {
		t.Fatalf("a topic in both maps should be rejected, got %v", err)
	}
	merged := Queue{Topics: map[string]ConsumerFunc{"a": consume}, Handlers: map[string]HandlerFunc{"b": handle}}.handlers()
	if len(merged) != 2 || merged["a"] == nil || merged["b"] == nil {
		t.Fatalf("handlers() = %v", merged)
	}
}
