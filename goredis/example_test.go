package goredis_test

import (
	"context"
	"errors"
	"time"

	"github.com/the-lanky/go-utils/v3/goredis"
)

func ExampleOpen() {
	ctx := context.Background()
	rdb, err := goredis.Open(ctx, goredis.GoRedisConfig{
		URL:         "redis://localhost:6379/0",
		KeyPrefix:   "orders",
		NotFoundTTL: 30 * time.Second,
	}, nil)
	if err != nil {
		panic(err)
	}
	defer rdb.Close()

	// The raw client does not add KeyPrefix; build keys with Key.
	rdb.Client().Incr(ctx, rdb.Key("visits", "home")) // orders:visits:home
}

type User struct {
	ID string
}

func ExampleRemember() {
	var rdb goredis.GoRedis
	var load func(context.Context) (User, error)
	ctx := context.Background()

	user, err := goredis.Remember(ctx, rdb, "user:42", 10*time.Minute, load)
	_, _ = user, err
}

func ExampleGoRedis_TryLock() {
	var rdb goredis.GoRedis
	var report func(context.Context) error
	ctx := context.Background()

	lock, err := rdb.TryLock(ctx, "lock:daily-report", time.Minute)
	if errors.Is(err, goredis.ErrLockNotAcquired) {
		return // another replica holds the lock
	}
	if err != nil {
		panic(err)
	}
	defer lock.Unlock(ctx)
	_ = report(ctx)
}

func ExampleGoRedis_Allow() {
	var rdb goredis.GoRedis
	res, err := rdb.Allow(context.Background(), "otp:+628123", 3, 10*time.Minute)
	if err == nil && !res.Allowed {
		_ = res.RetryAfter // tell the client when to try again
	}
}

type PaymentResult struct {
	ID string
}

func ExampleGoRedis_Idempotent() {
	var rdb goredis.GoRedis
	var charge func(context.Context) (PaymentResult, error)
	ctx := context.Background()

	var out PaymentResult
	replayed, err := rdb.Idempotent(ctx, "pay:"+"idem-key-1", 24*time.Hour, &out,
		func(ctx context.Context) (any, error) { return charge(ctx) })
	_, _ = replayed, err
}

type Invalidate struct {
	Key string
}

func ExampleGoRedis_Subscribe() {
	var rdb goredis.GoRedis
	var deleteLocal func(string)
	ctx := context.Background()

	go rdb.Subscribe(ctx, func(_ context.Context, m goredis.Message) error {
		var event Invalidate
		if err := m.Decode(&event); err != nil {
			return err
		}
		deleteLocal(event.Key)
		return nil
	}, "cache-invalidate")

	_ = rdb.Publish(ctx, "cache-invalidate", Invalidate{Key: "user:42"})
}

type Email struct {
	To string
}

func ExampleGoRedis_Consume() {
	var rdb goredis.GoRedis
	var send func(context.Context, Email) error
	ctx := context.Background()

	_, _ = rdb.Produce(ctx, "emails", Email{To: "a@example.com"}, goredis.WithMaxLen(100_000))

	_ = rdb.Consume(ctx, goredis.ConsumerConfig{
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
