# goredis

Use Redis for caching, locks, rate limiting, idempotency, Pub/Sub, and Streams.

`github.com/the-lanky/go-utils/v3/goredis`

Requires Redis 6.2 or newer. Every helper below adds `KeyPrefix` to the keys, channels and streams you pass in.

```go
package example

import (
	"context"
	"time"

	"github.com/the-lanky/go-utils/v3/goredis"
)

func connect(ctx context.Context) (goredis.GoRedis, error) {
	rdb, err := goredis.Open(ctx, goredis.GoRedisConfig{
		URL:         "redis://localhost:6379/0",
		KeyPrefix:   "orders",
		NotFoundTTL: 30 * time.Second,
	}, nil)
	if err != nil {
		return nil, err
	}
	// The raw client does not add KeyPrefix; build keys with Key.
	rdb.Client().Incr(ctx, rdb.Key("visits", "home")) // orders:visits:home
	return rdb, nil
}
```

`Open(ctx, cfg, log, opts...)` connects and pings, and returns an error.
`goredis.New(cfg, log, debug)` pings with a 5s timeout and stops the program
on failure.

- `rdb.Ping(ctx)` is for readiness checks and `rdb.Close()` for shutdown;
  register the client with [goapp](../goapp/README.md) to get both.
- `rdb.Client()` returns the raw go-redis `UniversalClient` for any other
  command (counters, hashes, sorted sets). Keys given to the raw client are
  not prefixed, so build them with `rdb.Key("user", id)`.
- `WithRedisOptions(func(*redis.UniversalOptions))` changes anything else, and
  `WithDebug(true)` logs each operation's key at Debug level (never values).

## Config

| Field | Key | Meaning |
|---|---|---|
| `URL` | `url` | `redis://` or `rediss://` URL; wins for the fields it carries |
| `Addr` | `address` | one `host:port` |
| `Addrs` | `addresses` | several addresses for a Cluster |
| `MasterName` | `master_name` | Sentinel master; `Addrs` are then the sentinels |
| `Username`, `Password`, `Database` | `username`, `password`, `database` | credentials and DB number |
| `TLS` | `tls` | use TLS |
| `ClientName` | `client_name` | `CLIENT SETNAME` |
| `PoolSize`, `MinIdleConns`, `MaxRetries` | `pool_size`, `min_idle_conns`, `max_retries` | pool; zero uses go-redis defaults |
| `DialTimeout`, `ReadTimeout`, `WriteTimeout`, `PoolTimeout` | `dial_timeout`, ... | timeouts; zero uses go-redis defaults |
| `KeyPrefix` | `key_prefix` | added to every key, channel and stream the helpers touch |
| `NotFoundTTL` | `not_found_ttl` | how long a loader's `ErrNotFound` is cached; zero turns it off |
| `TTLJitter` | `ttl_jitter` | ±fraction applied to cache TTLs; zero means 0.1, negative turns it off |

> **Note:** unlike the other packages, goredis keys are snake_case in YAML
> (`key_prefix`, not `keyPrefix`). Environment variable names are the same
> either way: `REDIS_KEY_PREFIX` under a parent key `redis`.

## Cache

Values are stored as JSON.

- `Save(ctx, key, v, ttl)` and `Get(ctx, key, &dest)` read and write single
  values; `ttl` 0 means no expiry. `Get` returns `goredis.ErrNotFound` on a miss.
- `SetNX(ctx, key, v, ttl)` writes only when the key is absent and reports
  whether it did.
- `Delete(ctx, keys...)` removes keys. `DeleteByPattern(ctx, "user:*", 500)`
  removes matching keys with `SCAN` and `UNLINK`, `500` keys per batch, so it
  doesn't block Redis.

Return `goredis.ErrNotFound` from a loader to cache the miss for `NotFoundTTL`.

```go
package example

import (
	"context"
	"time"

	"github.com/the-lanky/go-utils/v3/goredis"
)

type User struct {
	ID string
}

func findUser(ctx context.Context, rdb goredis.GoRedis, id string, load func(context.Context) (User, error)) (User, error) {
	return goredis.Remember(ctx, rdb, "user:"+id, 10*time.Minute, load)
}
```

`Remember` (typed) and `GetOrLoad` (with a `dest` pointer) do the following:
- They treat a Redis error as a miss, so an outage slows the service but doesn't break it.
- They vary each TTL by ±10% (`TTLJitter`) so keys written together don't expire together.

## Distributed lock

Use a lock for jobs that should run on one replica at a time.

```go
package example

import (
	"context"
	"errors"
	"time"

	"github.com/the-lanky/go-utils/v3/goredis"
)

func runReport(ctx context.Context, rdb goredis.GoRedis, report func(context.Context) error) error {
	lock, err := rdb.TryLock(ctx, "lock:daily-report", time.Minute)
	if errors.Is(err, goredis.ErrLockNotAcquired) {
		return nil // another replica holds the lock
	}
	if err != nil {
		return err
	}
	defer lock.Unlock(ctx)
	return report(ctx)
}
```

`Lock` waits until the lock is free or the context ends. Call `lock.Refresh` to extend the TTL of a long job. `ErrLockLost` means another replica may have acquired the lock.

## Rate limiting

`Allow` uses a sliding window and counts allowed hits. The result includes `Allowed`, `Remaining`, and `RetryAfter`.

```go
package example

import (
	"context"
	"time"

	"github.com/the-lanky/go-utils/v3/goredis"
)

func allowOTP(ctx context.Context, rdb goredis.GoRedis, phone string) (goredis.RateLimitResult, error) {
	return rdb.Allow(ctx, "otp:"+phone, 3, 10*time.Minute)
}
```

See [Fiber rate limiting](../fiber/gomiddleware/README.md#rate-limiting) to apply the limiter to routes.

## Idempotency

Use an idempotency key for retried POSTs or messages delivered twice.

```go
package example

import (
	"context"
	"time"

	"github.com/the-lanky/go-utils/v3/goredis"
)

type PaymentResult struct {
	ID string
}

func chargeOnce(ctx context.Context, rdb goredis.GoRedis, key string, charge func(context.Context) (PaymentResult, error)) (PaymentResult, bool, error) {
	var out PaymentResult
	replayed, err := rdb.Idempotent(ctx, "pay:"+key, 24*time.Hour, &out,
		func(ctx context.Context) (any, error) { return charge(ctx) })
	return out, replayed, err
}
```

The first call stores the result. Repeats return the stored result with `replayed=true`. A concurrent call returns `goredis.ErrInProgress` while the first call is running. A failure frees the key for a retry.

## Pub/Sub

Use Pub/Sub to signal every connected subscriber. Subscribers who are offline miss the message.

```go
package example

import (
	"context"

	"github.com/the-lanky/go-utils/v3/goredis"
)

type Invalidate struct {
	Key string
}

func listenForInvalidations(ctx context.Context, rdb goredis.GoRedis, deleteLocal func(string)) error {
	return rdb.Subscribe(ctx, func(_ context.Context, m goredis.Message) error {
		var event Invalidate
		if err := m.Decode(&event); err != nil {
			return err
		}
		deleteLocal(event.Key)
		return nil
	}, "cache-invalidate")
}

func invalidate(ctx context.Context, rdb goredis.GoRedis, key string) error {
	return rdb.Publish(ctx, "cache-invalidate", Invalidate{Key: key})
}
```

`Subscribe` blocks until the context ends. Handler errors and panics are logged.

## Streams

Use Streams as a durable job queue with consumer groups.

```go
package example

import (
	"context"
	"time"

	"github.com/the-lanky/go-utils/v3/goredis"
)

type Email struct {
	To string
}

func enqueueEmail(ctx context.Context, rdb goredis.GoRedis, email Email) (string, error) {
	return rdb.Produce(ctx, "emails", email, goredis.WithMaxLen(100_000))
}

func runMailer(ctx context.Context, rdb goredis.GoRedis, send func(context.Context, Email) error) error {
	return rdb.Consume(ctx, goredis.ConsumerConfig{
		Stream: "emails", Group: "mailer", Concurrency: 4,
		RetryAfter: 30 * time.Second, MaxDeliveries: 5,
	}, func(ctx context.Context, m goredis.StreamMessage) error {
		var email Email
		if err := m.Decode(&email); err != nil {
			return err
		}
		return send(ctx, email)
	})
}
```

`Consume` acknowledges a message when the handler returns nil. Errors and panics are retried. On cancellation, it waits for in-flight messages up to `Block` (2 seconds by default).

- Delivery is at least once, so make handlers idempotent: `rdb.Idempotent(ctx, "email:"+m.ID, ...)`.
- A message pending longer than `RetryAfter` is retried, including one left behind by a crashed worker. So set `RetryAfter` longer than your slowest handler.
- Dead-letter entries keep the original `data` and add `source_id`, `deliveries` and `error`.
- Pick [RabbitMQ](../gorabbit/README.md) when you need routing, delayed messages or very high volume. Pick Streams when you already run Redis and want simple queues.
