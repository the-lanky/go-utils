package gorabbit

import (
	"errors"
	"io"
	"testing"

	"github.com/rabbitmq/amqp091-go"
	"github.com/sirupsen/logrus"
)

// newTestRbt returns a client with no channel: if anything called Listen
// again (the old panic recovery did), the test would crash on a nil channel.
func newTestRbt() *rbt {
	log := logrus.New()
	log.SetOutput(io.Discard)
	return &rbt{log: log, cr: initCrypto("")}
}

func delivery(topic string) amqp091.Delivery {
	return amqp091.Delivery{RoutingKey: topic, MessageId: topic, Body: []byte(`{}`)}
}

func TestConsumerPanicDoesNotStopQueue(t *testing.T) {
	var handled []string
	consumers := GoRabbitConsumerMessages{
		"orders": {
			"order.bad": {Consume: func(amqp091.Delivery) error { panic("boom") }},
			"order.err": {Consume: func(amqp091.Delivery) error { return errors.New("failed") }},
			"order.ok": {Consume: func(m amqp091.Delivery) error {
				handled = append(handled, m.MessageId)
				return nil
			}},
		},
	}

	msgs := make(chan amqp091.Delivery, 6)
	msgs <- delivery("order.bad")
	msgs <- delivery("order.ok")
	msgs <- delivery("order.unknown") // no consumer registered
	msgs <- delivery("order.err")
	msgs <- delivery("order.bad")
	msgs <- delivery("order.ok")
	close(msgs)

	// Returns once the channel is closed; panics must not escape.
	newTestRbt().consumeMessages(consumers, "orders", msgs)

	if len(handled) != 2 {
		t.Fatalf("handled %v, want both order.ok messages", handled)
	}
}

func TestHandleDeliveryDecrypts(t *testing.T) {
	secret := "0123456789abcdef"
	enc, err := initCrypto(secret).encrypt(map[string]string{"id": "42"})
	if err != nil {
		t.Fatal(err)
	}

	var got string
	r := newTestRbt()
	r.withMessageEncryption = true
	r.cr = initCrypto(secret)
	consumers := GoRabbitConsumerMessages{
		"orders": {"order.created": {Consume: func(m amqp091.Delivery) error {
			got = string(m.Body)
			return nil
		}}},
	}

	r.handleDelivery(consumers, "orders", amqp091.Delivery{RoutingKey: "order.created", Body: enc})
	if got != `{"id":"42"}` {
		t.Fatalf("consumer got %q", got)
	}
}
