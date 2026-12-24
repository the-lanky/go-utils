package gorabbit

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rabbitmq/amqp091-go"
	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
)

// defaultExchange is the topic exchange used unless WithExchange is given.
const defaultExchange = "exchange"

// Queue configures one queue for ConsumeQueues.
type Queue struct {
	// Name is the durable queue to declare and consume.
	Name string
	// Topics maps each routing key bound to the queue to its handler.
	Topics map[string]ConsumerFunc
	// Handlers maps routing keys to handlers that also get a context. A
	// queue may use Topics, Handlers or both, but a routing key may appear
	// in only one of them.
	Handlers map[string]HandlerFunc
	// Concurrency is how many messages of this queue are handled at once.
	// The default, 1, keeps messages in order; higher values can handle them
	// out of order.
	Concurrency int
}

// Consume subscribes the queues in consumers, each with one handler at a
// time, and blocks until ctx is canceled or the client closes. See
// ConsumeQueues.
func (r *Client) Consume(ctx context.Context, consumers GoRabbitConsumerMessages) error {
	return r.ConsumeQueues(ctx, queuesFrom(consumers)...)
}

// ConsumeQueues declares and consumes queues on a dedicated connection and
// blocks until ctx is canceled or the client closes. It then stops taking
// deliveries and waits for running handlers, so handlers should return
// promptly during shutdown.
//
// If the first connection or subscription fails, ConsumeQueues returns the
// error. Once it has been consuming, a dropped connection is redialed with
// backoff and the queues are subscribed again, unless WithoutReconnect was
// given, in which case it returns the error.
func (r *Client) ConsumeQueues(ctx context.Context, queues ...Queue) error {
	if err := validateQueues(queues); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(r.lifetime, cancel)
	defer stop()
	if r.lifetime.Err() != nil || len(queues) == 0 {
		return nil
	}

	log := gologger.FromContext(ctx, r.log)
	backoff := r.settings.reconnectMin
	established := false
	for {
		subscribed, err := r.consumeSession(ctx, queues)
		if ctx.Err() != nil {
			return nil
		}
		if subscribed {
			established = true
			backoff = r.settings.reconnectMin
		}
		if !r.settings.reconnect || !established {
			return err
		}
		log.Warn("consumer disconnected, reconnecting", zap.Error(err), zap.Duration("backoff", backoff))
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		backoff = min(backoff*2, r.settings.reconnectMax)
	}
}

// consumeSession runs one connection's worth of consuming. It reports
// whether the queues were subscribed, and the error that ended the session
// (nil when ctx ended it).
func (r *Client) consumeSession(ctx context.Context, queues []Queue) (bool, error) {
	conn, channel, socket, err := r.settings.connect(ctx)
	if err != nil {
		return false, err
	}
	// Declarations can block waiting for a reply; closing the socket cancels
	// them if ctx ends during setup.
	stopSetup := context.AfterFunc(ctx, func() { _ = socket.Close() })

	session, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	failed := make(chan error, 1)
	err = r.subscribe(channel, queues, func(q Queue, deliveries <-chan amqp091.Delivery) {
		for range max(q.Concurrency, 1) {
			workers.Go(func() {
				if err := r.consumeMessages(session, q, deliveries); err != nil {
					select {
					case failed <- err:
					default:
					}
				}
			})
		}
	})
	setupDone := stopSetup() // false if ctx ended setup by closing the socket
	subscribed := err == nil && setupDone
	if subscribed {
		select {
		case <-ctx.Done():
		case err = <-failed:
		}
	}
	// Stop taking deliveries, let handlers finish and acknowledge, then
	// close; unacknowledged prefetched messages return to the queue.
	cancel()
	workers.Wait()
	_ = conn.CloseDeadline(time.Now().Add(5 * time.Second))
	_ = socket.Close()
	if !subscribed && err == nil {
		err = ctx.Err()
	}
	return subscribed, err
}

func (r *Client) subscribe(ch *amqp091.Channel, queues []Queue, start func(Queue, <-chan amqp091.Delivery)) error {
	s := r.settings
	if err := ch.ExchangeDeclare(s.exchange, "topic", true, false, false, false, nil); err != nil {
		return fmt.Errorf("gorabbit: declare exchange: %w", err)
	}
	dlx := s.exchange + ".dlx"
	if s.deadLetter {
		if err := ch.ExchangeDeclare(dlx, "direct", true, false, false, false, nil); err != nil {
			return fmt.Errorf("gorabbit: declare dead-letter exchange: %w", err)
		}
	}
	for _, q := range queues {
		var args amqp091.Table
		if s.deadLetter {
			dlq := q.Name + ".dlq"
			if _, err := ch.QueueDeclare(dlq, true, false, false, false, nil); err != nil {
				return fmt.Errorf("gorabbit: declare dead-letter queue %q: %w", dlq, err)
			}
			if err := ch.QueueBind(dlq, q.Name, dlx, false, nil); err != nil {
				return fmt.Errorf("gorabbit: bind dead-letter queue %q: %w", dlq, err)
			}
			args = amqp091.Table{"x-dead-letter-exchange": dlx, "x-dead-letter-routing-key": q.Name}
		}
		declared, err := ch.QueueDeclare(q.Name, true, false, false, false, args)
		if err != nil {
			return fmt.Errorf("gorabbit: declare queue %q: %w", q.Name, err)
		}
		for topic := range q.handlers() {
			if err := ch.QueueBind(declared.Name, topic, s.exchange, false, nil); err != nil {
				return fmt.Errorf("gorabbit: bind queue %q to %q: %w", declared.Name, topic, err)
			}
		}
		if s.manualAck {
			// Per consumer: applies to the Consume call below.
			if err := ch.Qos(max(s.prefetch, q.Concurrency), 0, false); err != nil {
				return fmt.Errorf("gorabbit: set prefetch for %q: %w", declared.Name, err)
			}
		}
		msgs, err := ch.Consume(declared.Name, "", !s.manualAck, false, false, false, nil)
		if err != nil {
			return fmt.Errorf("gorabbit: consume queue %q: %w", declared.Name, err)
		}
		start(q, msgs)
	}
	return nil
}

func (r *Client) consumeMessages(ctx context.Context, q Queue, msgs <-chan amqp091.Delivery) error {
	handlers := q.handlers()
	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-msgs:
			if ctx.Err() != nil {
				return nil // an unacknowledged message returns to the queue
			}
			if !ok {
				return fmt.Errorf("gorabbit: delivery channel closed for queue %q", q.Name)
			}
			r.handleDelivery(ctx, q.Name, handlers, msg)
		}
	}
}

func queuesFrom(consumers GoRabbitConsumerMessages) []Queue {
	queues := make([]Queue, 0, len(consumers))
	for name, topics := range consumers {
		q := Queue{Name: name, Topics: make(map[string]ConsumerFunc, len(topics)), Concurrency: 1}
		for topic, c := range topics {
			q.Topics[topic] = c.Consume
		}
		queues = append(queues, q)
	}
	return queues
}

func validateQueues(queues []Queue) error {
	seen := make(map[string]bool, len(queues))
	for _, q := range queues {
		switch {
		case strings.TrimSpace(q.Name) == "":
			return errors.New("gorabbit: queue name is required")
		case seen[q.Name]:
			return fmt.Errorf("gorabbit: queue %q listed twice", q.Name)
		case len(q.Topics)+len(q.Handlers) == 0:
			return fmt.Errorf("gorabbit: queue %q has no topics", q.Name)
		case q.Concurrency < 0:
			return fmt.Errorf("gorabbit: queue %q has negative concurrency", q.Name)
		}
		for topic := range q.Handlers {
			if _, ok := q.Topics[topic]; ok {
				return fmt.Errorf("gorabbit: queue %q has topic %q in both Topics and Handlers", q.Name, topic)
			}
		}
		seen[q.Name] = true
	}
	return nil
}

// handlers merges Topics and Handlers into one map of context-aware
// handlers. validateQueues rejects a topic that is in both.
func (q Queue) handlers() map[string]HandlerFunc {
	all := make(map[string]HandlerFunc, len(q.Topics)+len(q.Handlers))
	for topic, consume := range q.Topics {
		all[topic] = func(_ context.Context, msg amqp091.Delivery) error { return consume(msg) }
	}
	for topic, handle := range q.Handlers {
		all[topic] = handle
	}
	return all
}

// Listen starts legacy consumers and returns once subscriptions are ready.
//
// Deprecated: use Client.Consume with a cancellation context.
func (r *legacyClient) Listen(consumers GoRabbitConsumerMessages) {
	if err := r.subscribe(r.Channel(), queuesFrom(consumers), func(q Queue, messages <-chan amqp091.Delivery) {
		go func() {
			if err := r.consumeMessages(r.lifetime, q, messages); err != nil {
				gologger.FromContext(r.lifetime, r.log).Error("consumer stopped", zap.Error(err))
			}
		}()
	}); err != nil {
		r.log.Fatal("start consumers failed", zap.Error(err))
	}
}
