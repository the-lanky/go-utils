package gorabbit

import (
	"context"
	"fmt"
	"sync"

	"github.com/rabbitmq/amqp091-go"
	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
)

// defaultExchange is the topic exchange used unless WithExchange is given.
const defaultExchange = "exchange"

// Consume subscribes on a dedicated connection and blocks until ctx is
// canceled, the client closes, or a subscription fails. It waits for running
// handlers to finish. Handlers should return promptly during shutdown.
func (r *Client) Consume(ctx context.Context, consumers GoRabbitConsumerMessages) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(r.lifetime, cancel)
	defer stop()
	if r.lifetime.Err() != nil {
		return nil
	}
	if len(consumers) == 0 {
		return nil
	}

	_, channel, socket, err := r.settings.connect(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer socket.Close()
	// AMQP declarations and consumption setup can block while waiting for a
	// reply. Closing this dedicated socket also cancels those operations.
	stop = context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()

	var workers sync.WaitGroup
	defer workers.Wait()
	defer cancel()
	failed := make(chan error, 1)
	err = subscribe(channel, r.settings.exchange, consumers, func(queue string, deliveries <-chan amqp091.Delivery) {
		workers.Go(func() {
			if err := r.consumeMessages(ctx, consumers, queue, deliveries); err != nil {
				select {
				case failed <- err:
				default:
				}
			}
		})
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-failed:
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
}

func subscribe(ch *amqp091.Channel, exchange string, consumers GoRabbitConsumerMessages, start func(string, <-chan amqp091.Delivery)) error {
	if err := ch.ExchangeDeclare(exchange, "topic", true, false, false, false, nil); err != nil {
		return fmt.Errorf("gorabbit: declare exchange: %w", err)
	}
	for queue, topics := range consumers {
		q, err := ch.QueueDeclare(queue, true, false, false, false, nil)
		if err != nil {
			return fmt.Errorf("gorabbit: declare queue %q: %w", queue, err)
		}
		for topic := range topics {
			if err := ch.QueueBind(q.Name, topic, exchange, false, nil); err != nil {
				return fmt.Errorf("gorabbit: bind queue %q to %q: %w", q.Name, topic, err)
			}
		}
		msgs, err := ch.Consume(q.Name, "", true, false, false, false, nil)
		if err != nil {
			return fmt.Errorf("gorabbit: consume queue %q: %w", q.Name, err)
		}
		start(queue, msgs)
	}
	return nil
}

func (r *Client) consumeMessages(ctx context.Context, consumers GoRabbitConsumerMessages, queue string, msgs <-chan amqp091.Delivery) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-msgs:
			if ctx.Err() != nil {
				return nil
			}
			if !ok {
				return fmt.Errorf("gorabbit: delivery channel closed for queue %q", queue)
			}
			r.handleDelivery(ctx, consumers, queue, msg)
		}
	}
}

// Listen starts legacy consumers and returns once subscriptions are ready.
//
// Deprecated: use Client.Consume with a cancellation context.
func (r *legacyClient) Listen(consumers GoRabbitConsumerMessages) {
	if err := subscribe(r.ach, r.settings.exchange, consumers, func(queue string, messages <-chan amqp091.Delivery) {
		go func() {
			if err := r.consumeMessages(r.lifetime, consumers, queue, messages); err != nil {
				gologger.FromContext(r.lifetime, r.log).Error("consumer stopped", zap.Error(err))
			}
		}()
	}); err != nil {
		r.log.Fatal("start consumers failed", zap.Error(err))
	}
}
