package gorabbit_test

import (
	"context"
	"encoding/json"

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
	}, app.Logger(), gorabbit.WithExchange("orders"))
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
		Retries: 3, RetryDelay: 500, // milliseconds
	})
}

// WithURL sets the virtual host, TLS (amqps://) and anything else a URL carries.
func ExampleWithURL() {
	rbt, err := gorabbit.Open(context.Background(), gorabbit.GoRabbitConfiguration{}, nil,
		gorabbit.WithURL("amqps://orders:secret@mq.internal:5671/orders"))
	_, _ = rbt, err
}
