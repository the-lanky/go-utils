package gorabbit

import (
	"context"
	"errors"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rabbitmq/amqp091-go"
	"go.uber.org/zap"
)

// rabbitTest opens a client on a fresh exchange and cleans up its queues.
type rabbitTest struct {
	t        *testing.T
	ctx      context.Context
	client   *Client
	exchange string
	queue    string
}

func newRabbitTest(t *testing.T, opts ...Option) *rabbitTest {
	t.Helper()
	dsn := os.Getenv("GORABBIT_TEST_URL")
	if dsn == "" {
		t.Skip("GORABBIT_TEST_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	name := "go-utils-test-" + uuid.NewString()
	opts = append([]Option{WithURL(dsn), WithExchange(name)}, opts...)
	client, err := Open(ctx, GoRabbitConfiguration{}, zap.NewNop(), opts...)
	if err != nil {
		t.Fatal(err)
	}
	rt := &rabbitTest{t: t, ctx: ctx, client: client, exchange: name, queue: name + "-q"}
	t.Cleanup(func() {
		if ch, err := amqpChannel(dsn); err == nil {
			ch.QueueDelete(rt.queue, false, false, false)
			ch.QueueDelete(rt.queue+".dlq", false, false, false)
			ch.ExchangeDelete(name, false, false)
			ch.ExchangeDelete(name+".dlx", false, false)
			ch.Close()
		}
		client.Close()
	})
	return rt
}

func amqpChannel(dsn string) (*amqp091.Channel, error) {
	conn, err := amqp091.Dial(dsn)
	if err != nil {
		return nil, err
	}
	return conn.Channel()
}

// inspect reads a queue's counters on a throwaway connection: inspecting a
// missing queue closes the channel.
func (rt *rabbitTest) inspect(queue string) (amqp091.Queue, bool) {
	ch, err := amqpChannel(os.Getenv("GORABBIT_TEST_URL"))
	if err != nil {
		rt.t.Fatal(err)
	}
	defer ch.Close()
	q, err := ch.QueueInspect(queue)
	return q, err == nil
}

func (rt *rabbitTest) waitFor(what string, cond func() bool) {
	rt.t.Helper()
	for !cond() {
		select {
		case <-rt.ctx.Done():
			rt.t.Fatalf("timed out waiting for %s", what)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// consume runs ConsumeQueues in the background and waits until it subscribes.
func (rt *rabbitTest) consume(q Queue) (stop func() error) {
	rt.t.Helper()
	ctx, cancel := context.WithCancel(rt.ctx)
	done := make(chan error, 1)
	go func() { done <- rt.client.ConsumeQueues(ctx, q) }()
	rt.waitFor("consumer", func() bool {
		state, ok := rt.inspect(q.Name)
		return ok && state.Consumers >= 1
	})
	return func() error {
		cancel()
		select {
		case err := <-done:
			return err
		case <-rt.ctx.Done():
			return errors.New("consumer did not stop")
		}
	}
}

func (rt *rabbitTest) publish(topic string, msg any) {
	rt.t.Helper()
	if err := rt.client.Publish(rt.ctx, GoRabbitPublisherOption{Topic: topic, Message: msg}); err != nil {
		rt.t.Fatal(err)
	}
}

func TestManualAckRetriesOnceIntegration(t *testing.T) {
	rt := newRabbitTest(t, WithManualAck())
	var calls atomic.Int32
	redelivered := make(chan bool, 2)
	stop := rt.consume(Queue{Name: rt.queue, Topics: map[string]ConsumerFunc{
		"retry.test": func(m amqp091.Delivery) error {
			redelivered <- m.Redelivered
			if calls.Add(1) == 1 {
				return errors.New("first attempt fails")
			}
			return nil
		},
	}})
	rt.publish("retry.test", "x")
	for i, want := range []bool{false, true} {
		select {
		case got := <-redelivered:
			if got != want {
				t.Fatalf("delivery %d redelivered=%v, want %v", i+1, got, want)
			}
		case <-rt.ctx.Done():
			t.Fatalf("delivery %d did not arrive", i+1)
		}
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if q, _ := rt.inspect(rt.queue); q.Messages != 0 {
		t.Fatalf("%d messages left in the queue after a successful retry", q.Messages)
	}
}

func TestDeadLetterIntegration(t *testing.T) {
	rt := newRabbitTest(t, WithManualAck(), WithDeadLetter())
	var calls atomic.Int32
	stop := rt.consume(Queue{Name: rt.queue, Topics: map[string]ConsumerFunc{
		"dead.test": func(amqp091.Delivery) error {
			calls.Add(1)
			return errors.New("always fails")
		},
	}})
	rt.publish("dead.test", "poison")
	rt.waitFor("dead-lettered message", func() bool {
		q, ok := rt.inspect(rt.queue + ".dlq")
		return ok && q.Messages == 1
	})
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("handler ran %d times, want 2 (one retry)", n)
	}
}

func TestShutdownAcksInFlightIntegration(t *testing.T) {
	rt := newRabbitTest(t, WithManualAck())
	started := make(chan struct{})
	release := make(chan struct{})
	stop := rt.consume(Queue{Name: rt.queue, Topics: map[string]ConsumerFunc{
		"slow.test": func(amqp091.Delivery) error {
			close(started)
			<-release
			return nil
		},
	}})
	rt.publish("slow.test", "x")
	<-started
	stopped := make(chan error, 1)
	go func() { stopped <- stop() }()
	time.Sleep(100 * time.Millisecond) // shutdown has begun with the handler still running
	close(release)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if q, _ := rt.inspect(rt.queue); q.Messages != 0 {
		t.Fatalf("in-flight message was not acknowledged: %d left", q.Messages)
	}
}

func TestConcurrencyIntegration(t *testing.T) {
	const workers = 3
	rt := newRabbitTest(t, WithManualAck(), WithPrefetch(1)) // concurrency raises prefetch
	var running sync.WaitGroup
	running.Add(workers)
	release := make(chan struct{})
	stop := rt.consume(Queue{Name: rt.queue, Concurrency: workers, Topics: map[string]ConsumerFunc{
		"par.test": func(amqp091.Delivery) error {
			running.Done()
			<-release
			return nil
		},
	}})
	for range workers {
		rt.publish("par.test", "x")
	}
	all := make(chan struct{})
	go func() { running.Wait(); close(all) }()
	select {
	case <-all:
	case <-rt.ctx.Done():
		t.Fatal("handlers did not run concurrently")
	}
	close(release)
	if err := stop(); err != nil {
		t.Fatal(err)
	}
}

func TestReconnectIntegration(t *testing.T) {
	var mu sync.Mutex
	var sockets []net.Conn
	track := WithAMQPConfig(func(c *amqp091.Config) {
		c.Dial = func(network, addr string) (net.Conn, error) {
			conn, err := net.Dial(network, addr)
			if err == nil {
				mu.Lock()
				sockets = append(sockets, conn)
				mu.Unlock()
			}
			return conn, err
		}
	})
	dropAll := func() {
		mu.Lock()
		defer mu.Unlock()
		for _, s := range sockets {
			s.Close()
		}
		sockets = nil
	}

	rt := newRabbitTest(t, track, WithManualAck(), withReconnectBackoff(50*time.Millisecond, 200*time.Millisecond))
	received := make(chan string, 4)
	stop := rt.consume(Queue{Name: rt.queue, Topics: map[string]ConsumerFunc{
		"re.test": func(m amqp091.Delivery) error {
			received <- string(m.Body)
			return nil
		},
	}})
	rt.publish("re.test", "before")
	if got := <-received; got != `"before"` {
		t.Fatalf("got %s", got)
	}

	dropAll() // both the publishing and the consuming connection
	rt.waitFor("publisher to notice", func() bool { return rt.client.Connection().IsClosed() })
	rt.waitFor("consumer to resubscribe", func() bool {
		q, ok := rt.inspect(rt.queue)
		return ok && q.Consumers == 1
	})
	if err := rt.client.Ping(rt.ctx); err != nil { // reopens the publisher
		t.Fatalf("Ping after reconnect: %v", err)
	}
	rt.publish("re.test", "after")
	select {
	case got := <-received:
		if got != `"after"` {
			t.Fatalf("got %s", got)
		}
	case <-rt.ctx.Done():
		t.Fatal("message after reconnect was not delivered")
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
}

func TestWithoutReconnectReturnsErrorIntegration(t *testing.T) {
	var mu sync.Mutex
	var sockets []net.Conn
	track := WithAMQPConfig(func(c *amqp091.Config) {
		c.Dial = func(network, addr string) (net.Conn, error) {
			conn, err := net.Dial(network, addr)
			if err == nil {
				mu.Lock()
				sockets = append(sockets, conn)
				mu.Unlock()
			}
			return conn, err
		}
	})
	rt := newRabbitTest(t, track, WithoutReconnect())
	ctx, cancel := context.WithCancel(rt.ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- rt.client.ConsumeQueues(ctx, Queue{Name: rt.queue, Topics: map[string]ConsumerFunc{
			"x": func(amqp091.Delivery) error { return nil },
		}})
	}()
	rt.waitFor("consumer", func() bool {
		q, ok := rt.inspect(rt.queue)
		return ok && q.Consumers == 1
	})
	mu.Lock()
	for _, s := range sockets {
		s.Close()
	}
	mu.Unlock()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("ConsumeQueues returned nil after the connection dropped")
		}
	case <-rt.ctx.Done():
		t.Fatal("ConsumeQueues kept running without reconnect")
	}
	if err := rt.client.Ping(rt.ctx); !errors.Is(err, amqp091.ErrClosed) {
		t.Fatalf("Ping = %v, want ErrClosed", err)
	}
}
