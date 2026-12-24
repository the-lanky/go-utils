package gorabbit

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rabbitmq/amqp091-go"
	"go.uber.org/zap"
)

// fakeAck records how a delivery was settled.
type fakeAck struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeAck) record(s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
	return nil
}
func (f *fakeAck) Ack(uint64, bool) error { return f.record("ack") }
func (f *fakeAck) Nack(_ uint64, _ bool, requeue bool) error {
	if requeue {
		return f.record("nack-requeue")
	}
	return f.record("nack")
}
func (f *fakeAck) Reject(_ uint64, requeue bool) error {
	if requeue {
		return f.record("reject-requeue")
	}
	return f.record("reject")
}

func TestManualAckSettlement(t *testing.T) {
	topics := map[string]ConsumerFunc{
		"ok":    func(amqp091.Delivery) error { return nil },
		"err":   func(amqp091.Delivery) error { return errors.New("failed") },
		"panic": func(amqp091.Delivery) error { panic("boom") },
	}
	cases := []struct {
		topic       string
		redelivered bool
		encrypted   bool
		want        string
	}{
		{"ok", false, false, "ack"},
		{"ok", true, false, "ack"},
		{"err", false, false, "nack-requeue"},
		{"err", true, false, "reject"},
		{"panic", false, false, "nack-requeue"},
		{"panic", true, false, "reject"},
		{"unknown", false, false, "reject"},
		{"ok", false, true, "reject"}, // body isn't valid ciphertext
	}
	for _, c := range cases {
		r := newTestRbt()
		r.settings.manualAck = true
		if c.encrypted {
			r.withMessageEncryption = true
			r.cr = initCrypto("0123456789abcdef")
		}
		ack := &fakeAck{}
		r.handleDelivery(context.Background(), "q", Queue{Topics: topics}.handlers(), amqp091.Delivery{
			Acknowledger: ack, RoutingKey: c.topic, Redelivered: c.redelivered, Body: []byte("not-ciphertext"),
		})
		if len(ack.calls) != 1 || ack.calls[0] != c.want {
			t.Errorf("topic %q redelivered=%v encrypted=%v: settled %v, want %s", c.topic, c.redelivered, c.encrypted, ack.calls, c.want)
		}
	}
}

func TestAutoAckDoesNotSettle(t *testing.T) {
	r := newTestRbt()
	ack := &fakeAck{}
	r.handleDelivery(context.Background(), "q", Queue{Topics: map[string]ConsumerFunc{
		"err": func(amqp091.Delivery) error { return errors.New("failed") },
	}}.handlers(), amqp091.Delivery{Acknowledger: ack, RoutingKey: "err"})
	if len(ack.calls) != 0 {
		t.Fatalf("auto-ack mode settled the message: %v", ack.calls)
	}
}

func TestQueueConcurrency(t *testing.T) {
	const workers = 3
	r := newTestRbt()
	var running sync.WaitGroup
	running.Add(workers)
	release := make(chan struct{})
	q := Queue{Name: "orders", Concurrency: workers, Topics: map[string]ConsumerFunc{
		"t": func(amqp091.Delivery) error {
			running.Done()
			<-release
			return nil
		},
	}}
	msgs := make(chan amqp091.Delivery, workers)
	for range workers {
		msgs <- amqp091.Delivery{RoutingKey: "t"}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var done sync.WaitGroup
	for range q.Concurrency {
		done.Go(func() { r.consumeMessages(ctx, q, msgs) })
	}
	all := make(chan struct{})
	go func() { running.Wait(); close(all) }()
	select {
	case <-all:
	case <-time.After(2 * time.Second):
		t.Fatal("handlers did not run concurrently")
	}
	close(release)
	cancel()
	done.Wait()
}

func TestValidateQueues(t *testing.T) {
	topics := map[string]ConsumerFunc{"t": func(amqp091.Delivery) error { return nil }}
	cases := map[string][]Queue{
		"queue name is required": {{Topics: topics}},
		"listed twice":           {{Name: "a", Topics: topics}, {Name: "a", Topics: topics}},
		"has no topics":          {{Name: "a"}},
		"negative concurrency":   {{Name: "a", Topics: topics, Concurrency: -1}},
	}
	for want, queues := range cases {
		if err := validateQueues(queues); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("validateQueues = %v, want %q", err, want)
		}
	}
	if err := validateQueues([]Queue{{Name: "a", Topics: topics}}); err != nil {
		t.Fatal(err)
	}
}

func TestOpenValidatesConsumerOptions(t *testing.T) {
	noDial := WithAMQPConfig(func(conf *amqp091.Config) {
		conf.Dial = func(string, string) (net.Conn, error) { return nil, errors.New("no dial in this test") }
	})
	cases := map[string]Option{
		"prefetch must be at least 1": WithPrefetch(0),
		"invalid reconnect backoff":   withReconnectBackoff(time.Second, time.Millisecond),
	}
	for want, opt := range cases {
		_, err := Open(context.Background(), GoRabbitConfiguration{}, zap.NewNop(), opt, noDial)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Open = %v, want %q", err, want)
		}
	}
}

func TestQueuesFromKeepsHandlers(t *testing.T) {
	called := false
	queues := queuesFrom(GoRabbitConsumerMessages{
		"orders": {"order.created": {Consume: func(amqp091.Delivery) error { called = true; return nil }}},
	})
	if len(queues) != 1 || queues[0].Name != "orders" || queues[0].Concurrency != 1 {
		t.Fatalf("queues = %+v", queues)
	}
	_ = queues[0].Topics["order.created"](amqp091.Delivery{})
	if !called {
		t.Fatal("handler not carried over")
	}
}
