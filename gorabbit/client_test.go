package gorabbit

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rabbitmq/amqp091-go"
	"go.uber.org/zap"
)

func TestOpenCancelsAMQPHandshake(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dialed := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		_, err := Open(ctx, GoRabbitConfiguration{}, zap.NewNop(), WithAMQPConfig(func(conf *amqp091.Config) {
			conf.Dial = func(_, _ string) (net.Conn, error) {
				close(dialed)
				return client, nil
			}
		}))
		result <- err
	}()
	select {
	case <-dialed:
	case err := <-result:
		t.Fatalf("open failed before dialing: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("client did not dial")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("open did not stop after cancellation")
	}
}

func TestConsumeStopsOnCancellation(t *testing.T) {
	r := newTestRbt()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	messages := make(chan amqp091.Delivery, 2)
	messages <- delivery("order.new")
	messages <- delivery("order.new")
	consumers := GoRabbitConsumerMessages{
		"orders": {"order.new": {Consume: func(amqp091.Delivery) error {
			calls++
			cancel()
			return nil
		}}},
	}
	if err := r.consumeMessages(ctx, consumers, "orders", messages); err != nil || calls != 1 {
		t.Fatalf("calls = %d, error = %v", calls, err)
	}
}

func TestRabbitIntegration(t *testing.T) {
	dsn := os.Getenv("GORABBIT_TEST_URL")
	if dsn == "" {
		t.Skip("GORABBIT_TEST_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := Open(ctx, GoRabbitConfiguration{}, zap.NewNop(), WithURL(dsn))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	ch := r.Channel()
	if err := ch.ExchangeDeclare(defaultExchange, "topic", true, false, false, false, nil); err != nil {
		t.Fatal(err)
	}
	queue, err := ch.QueueDeclare("go-utils-test-"+uuid.NewString(), true, false, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}

	defer ch.QueueDelete(queue.Name, false, false, false)

	workerCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	received := make(chan string, 2)
	go func() {
		done <- r.Consume(workerCtx, GoRabbitConsumerMessages{
			queue.Name: {"lifecycle.test": {Consume: func(msg amqp091.Delivery) error {
				received <- string(msg.Body)
				return nil
			}}},
		})
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		state, err := ch.QueueInspect(queue.Name)
		if err != nil {
			t.Fatal(err)
		}
		if state.Consumers == 1 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("consumer stopped before subscribing: %v", err)
		case <-ctx.Done():
			t.Fatal("consumer did not subscribe")
		case <-ticker.C:
		}
	}
	if err := r.Publish(ctx, GoRabbitPublisherOption{Topic: "lifecycle.test", Message: "hello"}); err != nil {
		t.Fatal(err)
	}
	select {
	case body := <-received:
		if body != `"hello"` {
			t.Fatalf("body = %q", body)
		}
	case <-ctx.Done():
		t.Fatal("message was not delivered")
	}
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("consumer did not stop")
	}
	if err := r.Publish(ctx, GoRabbitPublisherOption{Topic: "lifecycle.test", Message: "still connected"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ch.QueueDelete(queue.Name, false, false, false); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Ping(ctx); !errors.Is(err, amqp091.ErrClosed) {
		t.Fatalf("ping after Close returned %v", err)
	}
}

func TestOpenRejectsEmptyExchange(t *testing.T) {
	_, err := Open(context.Background(), GoRabbitConfiguration{}, zap.NewNop(),
		WithExchange(" "),
		WithAMQPConfig(func(conf *amqp091.Config) {
			conf.Dial = func(_, _ string) (net.Conn, error) {
				t.Error("Open dialed despite an empty exchange")
				return nil, errors.New("unexpected dial")
			}
		}))
	if err == nil || err.Error() != "gorabbit: exchange name is required" {
		t.Fatalf("error = %v", err)
	}
}

func TestWithExchange(t *testing.T) {
	s := settings{exchange: defaultExchange}
	WithExchange("orders")(&s)
	if s.exchange != "orders" {
		t.Fatalf("exchange = %q", s.exchange)
	}
}

func TestRabbitCustomExchangeIntegration(t *testing.T) {
	dsn := os.Getenv("GORABBIT_TEST_URL")
	if dsn == "" {
		t.Skip("GORABBIT_TEST_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	name := "go-utils-test-" + uuid.NewString()
	r, err := Open(ctx, GoRabbitConfiguration{}, zap.NewNop(), WithURL(dsn), WithExchange(name))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	ch := r.Channel()
	defer ch.ExchangeDelete(name, false, false)
	queue := name + "-queue"
	defer ch.QueueDelete(queue, false, false, false)

	workerCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	received := make(chan string, 1)
	go func() {
		done <- r.Consume(workerCtx, GoRabbitConsumerMessages{
			queue: {"exchange.test": {Consume: func(msg amqp091.Delivery) error {
				received <- msg.Exchange + " " + string(msg.Body)
				return nil
			}}},
		})
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	// Inspecting a queue that doesn't exist yet closes the channel, so use a
	// throwaway channel for each attempt.
	subscribed := func() bool {
		probe, err := r.Connection().Channel()
		if err != nil {
			t.Fatal(err)
		}
		defer probe.Close()
		state, err := probe.QueueInspect(queue)
		return err == nil && state.Consumers == 1
	}
	for !subscribed() {
		select {
		case err := <-done:
			t.Fatalf("consumer stopped before subscribing: %v", err)
		case <-ctx.Done():
			t.Fatal("consumer did not subscribe")
		case <-ticker.C:
		}
	}
	if err := r.Publish(ctx, GoRabbitPublisherOption{Topic: "exchange.test", Message: "hi"}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-received:
		if want := name + ` "hi"`; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	case <-ctx.Done():
		t.Fatal("message was not delivered on the custom exchange")
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
