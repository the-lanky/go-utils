# gorabbit

Publish and consume topic messages through RabbitMQ.

`github.com/the-lanky/go-utils/v3/gorabbit`

Open a client at startup and register it for readiness and shutdown. Run
`Consume` as a `goapp.Background` worker.

```go
package example

import (
	"context"

	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/gorabbit"
)

func registerOrders(ctx context.Context, app *goapp.App, dsn string,
	handle gorabbit.ConsumerFunc,
) (*gorabbit.Client, error) {
	rbt, err := gorabbit.Open(ctx, gorabbit.GoRabbitConfiguration{}, app.Logger(),
		gorabbit.WithURL(dsn))
	if err != nil {
		return nil, err
	}
	app.Register("rabbitmq", rbt)
	app.Background("orders", func(ctx context.Context) error {
		return rbt.Consume(ctx, gorabbit.GoRabbitConsumerMessages{
			"orders-service": {
				"order.created": {Consume: handle},
			},
		})
	})
	return rbt, nil
}

func publishOrder(ctx context.Context, rbt *gorabbit.Client, order any) error {
	return rbt.Publish(ctx, gorabbit.GoRabbitPublisherOption{
		Topic: "order.created", Message: order, Retries: 3, RetryDelay: 500,
	})
}
```

`Consume` declares the durable topic exchange `exchange` and subscribes
on a dedicated connection. Publishers need that exchange to exist before
sending. On context cancellation, `Consume` stops taking deliveries and
waits for running handlers. A handler should return promptly during
shutdown. `Ping` checks the publishing connection and channel, which the
driver monitors with broker heartbeats. `Connection()` and `Channel()`
expose the publishing connection and channel.

Deliveries are auto-acknowledged. If a handler errors or panics, the
failure is logged and the queue continues with the next delivery. The
existing `Secret` setting still controls message encryption. The legacy
`New`, `Listen`, and `GoRabbit` API is deprecated.
