package gorabbit_test

import (
	"context"
	"encoding/json"
	"time"

	"github.com/rabbitmq/amqp091-go"
	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/gorabbit"
)

type OrderCreated struct {
	ID string `json:"id"`
}

func Example() {
	ctx := context.Background()
	var app *goapp.App // goapp.New(...)

	rbt, err := gorabbit.Open(ctx, gorabbit.GoRabbitConfiguration{
		Host: "localhost", Port: "5672", User: "guest", Password: "guest",
	}, app.Logger(), gorabbit.WithExchange("orders"), gorabbit.WithAppID("orders-service"),
		gorabbit.WithManualAck(), gorabbit.WithDeadLetter())
	if err != nil {
		panic(err)
	}
	app.Register("rabbitmq", rbt)

	// Queue "orders-service" receives topic "order.created" from the
	// "orders" exchange.
	app.Background("orders", func(ctx context.Context) error {
		return rbt.Consume(ctx, gorabbit.GoRabbitConsumerMessages{
			"orders-service": {
				"order.created": {Consume: func(msg amqp091.Delivery) error {
					var ev OrderCreated // msg.Body is JSON, already decrypted
					return json.Unmarshal(msg.Body, &ev)
				}},
			},
		})
	})

	_ = rbt.Publish(ctx, gorabbit.GoRabbitPublisherOption{
		Topic: "order.created", Message: OrderCreated{ID: "A-1"},
		Retries: 3, RetryInterval: 500 * time.Millisecond, // 3 attempts in all
	})
}

// WithURL sets the virtual host, TLS (amqps://) and anything else a URL carries.
func ExampleWithURL() {
	rbt, err := gorabbit.Open(context.Background(), gorabbit.GoRabbitConfiguration{}, nil,
		gorabbit.WithURL("amqps://orders:secret@mq.internal:5671/orders"))
	_, _ = rbt, err
}

// ConsumeQueues sets a concurrency per queue.
func ExampleClient_ConsumeQueues() {
	var rbt *gorabbit.Client // gorabbit.Open(...)
	var sendEmail, handleOrder gorabbit.ConsumerFunc

	err := rbt.ConsumeQueues(context.Background(),
		gorabbit.Queue{Name: "emails", Concurrency: 8, Topics: map[string]gorabbit.ConsumerFunc{
			"email.send": sendEmail,
		}},
		gorabbit.Queue{Name: "orders", Topics: map[string]gorabbit.ConsumerFunc{ // Concurrency 1: in order
			"order.created": handleOrder,
		}},
	)
	_ = err
}
