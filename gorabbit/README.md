# gorabbit

Publish and consume topic messages through RabbitMQ, with manual
acknowledgement, dead-lettering, per-queue concurrency, automatic reconnect
and optional AES encryption.

`github.com/the-lanky/go-utils/v3/gorabbit`

Open a client at startup, register it for readiness and shutdown, and run
`Consume` as a `goapp.Background` worker.

```go
package example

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

func setup(ctx context.Context, app *goapp.App) (*gorabbit.Client, error) {
	rbt, err := gorabbit.Open(ctx, gorabbit.GoRabbitConfiguration{
		Host: "localhost", Port: "5672", User: "guest", Password: "guest",
	}, app.Logger(), gorabbit.WithExchange("orders"), gorabbit.WithAppID("orders-service"),
		gorabbit.WithManualAck(), gorabbit.WithDeadLetter())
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
		Retries: 3, RetryInterval: 500 * time.Millisecond, // 3 attempts in all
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
  `Retries` is the total number of attempts, the first one included
  (default 1). This matches gopostgres; gohttp counts only the extra ones.
  `RetryInterval` is the wait between attempts (default 2s). All attempts
  and waits share the publish timeout, 10 seconds unless you change it with
  `WithPublishTimeout(d)`; `0` leaves only your context's deadline. A message
  that can't be encoded to JSON or encrypted fails at once, without retries.
- **Message properties.** Each message gets a new `MessageId`. `ContentType`
  is `application/json`, or `text/plain` when the body is encrypted (it is
  then base64 text). `AppId` comes from the option, or from `WithAppID` when
  the option's is empty. `UserId` is sent as given; RabbitMQ only accepts it
  when it equals the user the client connected as. Otherwise the broker drops
  the message and closes the publishing channel, but `Publish` still returns
  nil, because it doesn't wait for publisher confirms. The next `Publish`
  reopens the channel. Leave `UserId` empty unless you need it.
- **Consume.** Each handler receives the `amqp091.Delivery` with `Body`
  already decrypted. `Consume` uses its own connection and blocks until ctx is
  cancelled; it then stops taking deliveries and waits for running handlers,
  so a handler should return promptly during shutdown.

## Acknowledgement and retries

By default deliveries are **auto-acknowledged**: if a handler returns an
error or panics, the failure is logged and the message is gone. Turn on
manual acknowledgement for anything you can't afford to lose:

```go
rbt, err := gorabbit.Open(ctx, cfg, log,
	gorabbit.WithManualAck(),  // ack after the handler returns nil
	gorabbit.WithDeadLetter(), // keep messages that fail twice in <queue>.dlq
	gorabbit.WithPrefetch(20), // unacknowledged messages per consumer (default 10)
)
```

With `WithManualAck`, each message is settled after its handler runs:

| Handler result | What happens |
|---|---|
| returns nil | acknowledged |
| error or panic, first delivery | requeued once |
| error or panic, redelivered | rejected: moved to the dead-letter queue, or dropped without one |
| no handler for the topic, or decrypt fails | rejected at once |

Messages are delivered at least once, so make handlers idempotent, for
example with [goredis `Idempotent`](../goredis/README.md#idempotency) keyed on
`msg.MessageId`. Don't call `msg.Ack`, `Nack` or `Reject` yourself.

`WithDeadLetter` declares a direct exchange `<exchange>.dlx` and a queue
`<queue>.dlq` per consumed queue, and sets `x-dead-letter-exchange` on the
queue. RabbitMQ refuses to redeclare an existing queue with different
arguments (`PRECONDITION_FAILED`), so to enable it on a queue that already
exists, delete the queue or move its messages first.

On shutdown with manual ack, in-flight handlers finish and acknowledge their
message before the connection closes; prefetched messages that weren't
started go back to the queue.

## Concurrency

`Consume` handles one message per queue at a time, in order. For more, use
`ConsumeQueues` with a `Concurrency` per queue:

```go
err := rbt.ConsumeQueues(ctx,
	gorabbit.Queue{Name: "emails", Concurrency: 8, Topics: map[string]gorabbit.ConsumerFunc{
		"email.send": sendEmail,
	}},
	gorabbit.Queue{Name: "orders", Topics: map[string]gorabbit.ConsumerFunc{ // Concurrency 1: in order
		"order.created": handleOrder,
	}},
)
```

With `Concurrency` above 1, messages from that queue can be handled out of
order. With manual ack, the prefetch is raised to at least `Concurrency`.

## Handlers with a context

A handler in `Queue.Handlers` also gets a `context.Context`:

```go
err := rbt.ConsumeQueues(ctx, gorabbit.Queue{
	Name: "orders",
	Handlers: map[string]gorabbit.HandlerFunc{
		"order.created": func(ctx context.Context, msg amqp091.Delivery) error {
			return orders.Create(ctx, msg.Body) // database calls get ctx
		},
	},
})
```

- The context is cancelled when consuming stops, and carries the `messageId`
  and `topic` log fields for `gologger.FromContext`. With
  [gootel](../gootel/README.md#rabbitmq) it also carries the publisher's trace.
- `Topics` and `Handlers` can be mixed in one queue, but a routing key may be
  in only one of them. Retries, manual ack, dead-lettering and panic
  recovery work the same for both.

## Hooks

`WithPublishHook` and `WithConsumeHook` run your code around every message,
for tracing, metrics or auditing. gootel's `RabbitHooks` is built on them.

```go
rbt, err := gorabbit.Open(ctx, cfg, log,
	gorabbit.WithPublishHook(func(ctx context.Context, topic string, msg *amqp091.Publishing) func(error) {
		msg.Headers = amqp091.Table{"tenant": tenantFrom(ctx)} // runs before the first attempt
		return func(err error) { recordPublish(topic, err) }  // after the last attempt
	}),
	gorabbit.WithConsumeHook(func(ctx context.Context, queue string, msg amqp091.Delivery) (context.Context, func(error)) {
		ctx = withTenant(ctx, msg.Headers["tenant"]) // the handler gets this ctx
		return ctx, func(err error) { recordHandled(queue, err) }
	}),
)
```

- A publish hook runs once per `Publish`, after the message is encoded (an
  encode error skips the hooks), and may change the message. Its returned
  function, which may be nil, gets the final result after retries.
- A consume hook runs for each message before the handler and returns the
  handler's context. Its returned function gets `nil`, the handler's error,
  an error for a panic, or why the message couldn't be handled (no handler,
  undecryptable).
- Hooks run in the order given; their returned functions run in reverse.

## Reconnect

Reconnection is on by default.

- If the first connection or subscription fails, `Consume` returns the error,
  because that usually means bad configuration. Once it has been consuming, a
  dropped connection is redialed with backoff (1s, doubling to 30s) and the
  queues are subscribed again. Messages that were unacknowledged when the
  connection dropped are redelivered by the broker.
- The publishing connection reopens on the next `Publish` or `Ping`, so
  `/readyz` recovers once the broker is back.

`WithoutReconnect()` restores the old behaviour: `Consume` returns an error
when its connection drops (so a `goapp.Background` worker stops the service
for the orchestrator to restart), and `Publish` and `Ping` fail until the
client is opened again.

Every publisher and consumer must share the same `Secret`. By default
messages are encrypted with AES-CFB, which hides their contents but does not
detect tampering. `WithAEAD()` makes `Publish` use AES-GCM (through
[goencrypt](../goencrypt/README.md)), so a modified message fails to decrypt
and is rejected like any undecryptable one. Consumers read both formats with
or without the option, so to switch: upgrade every consumer of the exchange
first, then turn on `WithAEAD()` for the publishers. AES-GCM becomes the
default in the next major version.

## Options

| Option | Default | Effect |
|---|---|---|
| `WithURL(dsn)` | built from the config fields | full AMQP(S) URL, for a virtual host or TLS |
| `WithExchange(name)` | `exchange` | topic exchange for publishing and consuming |
| `WithAppID(name)` | empty | `AppId` of published messages that don't set their own |
| `WithManualAck()` | off | acknowledge after the handler; retry once |
| `WithPrefetch(n)` | 10 | unacknowledged messages per consumer, with manual ack |
| `WithDeadLetter()` | off | declare `<exchange>.dlx` and `<queue>.dlq` |
| `WithoutReconnect()` | reconnect on | fail instead of reconnecting |
| `WithAEAD()` | off (AES-CFB) | publish with AES-GCM, which detects tampering; needs `Secret` |
| `WithPublishTimeout(d)` | 10s | time limit for all attempts of one `Publish`; `0` = only the caller's context |
| `WithAMQPConfig(fn)` | none | adjust the driver config, e.g. heartbeat or TLS |
| `WithPublishHook(h)`, `WithConsumeHook(h)` | none | run code around each publish or handled message (see [Hooks](#hooks)) |

## Lifecycle

`Ping` checks the publishing connection and channel, which the driver
monitors with broker heartbeats, and reopens them when reconnect is on.
`Close` stops consumers and closes the connection; nothing reconnects after
it. `Connection()` and `Channel()` return the current publishing connection
and channel; after a reconnect they are new objects, so don't keep them.

## Deprecated

`New`, `Listen` and the `GoRabbit` interface still work, without manual ack
or reconnect. Use `Open`, `Consume` and `*gorabbit.Client` instead.

`GoRabbitPublisherOption.RetryDelay` (an `int` in milliseconds) still works.
Use `RetryInterval`, a `time.Duration`; it wins when both are set.
