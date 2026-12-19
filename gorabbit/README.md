# gorabbit

Publish and consume topic messages through RabbitMQ, with optional AES encryption.

`github.com/the-lanky/go-utils/v3/gorabbit`

Open a client at startup, register it for readiness and shutdown, and run
`Consume` as a `goapp.Background` worker.

```go
package example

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

func setup(ctx context.Context, app *goapp.App) (*gorabbit.Client, error) {
	rbt, err := gorabbit.Open(ctx, gorabbit.GoRabbitConfiguration{
		Host: "localhost", Port: "5672", User: "guest", Password: "guest",
	}, app.Logger(), gorabbit.WithExchange("orders"))
	if err != nil {
		return nil, err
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
	return rbt, nil
}

func publishOrder(ctx context.Context, rbt *gorabbit.Client, id string) error {
	return rbt.Publish(ctx, gorabbit.GoRabbitPublisherOption{
		Topic: "order.created", Message: OrderCreated{ID: id},
		Retries: 3, RetryDelay: 500, // milliseconds
	})
}
```

## Config

| Field | Key | Meaning |
|---|---|---|
| `Host`, `Port` | `host`, `port` | broker address |
| `User`, `Password` | `user`, `password` | credentials |
| `Secret` | `secret` | AES key of 16, 24 or 32 bytes; empty turns encryption off |
| `Debug` | `debug` | logs every message payload (consumed ones at Info level); keep it off in production |

These fields build `amqp://user:password@host:port/` on the default virtual
host. `WithExchange(name)` sets the topic exchange (default `exchange`). For another virtual host, TLS or anything else a URL carries, use
`gorabbit.WithURL("amqps://user:pass@host:5671/vhost")`, which replaces the
fields. `WithAMQPConfig(func(*amqp091.Config))` adjusts the driver settings,
for example the heartbeat or a TLS config.

## Messages

- **Exchange.** `Consume` declares one durable topic exchange and binds each
  queue to its topics. It is named `exchange` unless you pass
  `WithExchange("orders")`; every publisher and consumer of the same topics
  must use the same name. Publishers send to that exchange, so it must exist
  (start a consumer first, or declare it yourself).
- **Publish.** The message is encoded as JSON and, with a `Secret`, encrypted.
  `Retries` is the total number of attempts (default 1; unlike gohttp, it
  counts the first try) and `RetryDelay` the wait between them in
  **milliseconds** (default 2000). All attempts share a 10 second limit.
  `UserId` and `AppId` are currently ignored.
- **Consume.** Each handler receives the `amqp091.Delivery` with `Body`
  already decrypted. `Consume` uses its own connection and blocks until ctx is
  cancelled; it then stops taking deliveries and waits for running handlers,
  so a handler should return promptly during shutdown.

> **Warning:** deliveries are **auto-acknowledged**. If a handler returns an
> error or panics, the failure is logged and the message is **gone**; it is
> not requeued. Make handlers record failures themselves (a retry table, an
> outbox) until manual acknowledgement is added. See the
> [roadmap](../docs/ROADMAP.md).

Encryption is AES-CFB without authentication. It hides message contents but
does not detect tampering. Every publisher and consumer must share the same
`Secret`.

## Lifecycle

`Ping` checks the publishing connection and channel, which the driver
monitors with broker heartbeats. `Close` closes them. `Connection()` and
`Channel()` expose the publishing connection and channel for anything else.

## Deprecated

`New`, `Listen` and the `GoRabbit` interface still work. Use `Open`,
`Consume` and `*gorabbit.Client` instead.
