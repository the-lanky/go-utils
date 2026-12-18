package goredis

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
)

// Integration tests run against a real Redis 6.2+:
//
//	docker run --rm -d -p 56379:6379 redis:7
//	GOREDIS_TEST_URL=redis://localhost:56379/0 go test ./goredis/
func openTest(t *testing.T, conf GoRedisConfig) GoRedis {
	t.Helper()
	url := os.Getenv("GOREDIS_TEST_URL")
	if url == "" {
		t.Skip("GOREDIS_TEST_URL not set")
	}
	conf.URL = url
	conf.KeyPrefix = fmt.Sprintf("test:%s:%d", t.Name(), time.Now().UnixNano())
	log := logrus.New()
	log.SetOutput(io.Discard)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, err := Open(ctx, conf, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = r.DeleteByPattern(context.Background(), "*", 100)
		_ = r.Close()
	})
	return r
}

type user struct {
	ID   int
	Name string
}

func TestIntegrationCache(t *testing.T) {
	r := openTest(t, GoRedisConfig{})
	ctx := context.Background()

	if err := r.Save(ctx, "user:1", user{1, "Ann"}, time.Minute); err != nil {
		t.Fatal(err)
	}
	var u user
	if err := r.Get(ctx, "user:1", &u); err != nil || u.Name != "Ann" {
		t.Fatalf("Get = %+v, %v", u, err)
	}
	if n, _ := r.Client().Exists(ctx, r.Key("user", "1")).Result(); n != 1 {
		t.Fatal("key not stored under prefix")
	}
	if err := r.Get(ctx, "missing", &u); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing key: %v", err)
	}

	ok, err := r.SetNX(ctx, "user:1", user{2, "Bob"}, time.Minute)
	if err != nil || ok {
		t.Fatalf("SetNX on existing key = %v, %v", ok, err)
	}

	_ = r.Save(ctx, "user:2", user{2, "Bob"}, time.Minute)
	_ = r.Save(ctx, "order:1", 1, time.Minute)
	if err := r.DeleteByPattern(ctx, "user:*", 1); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(ctx, "user:2", &u); !errors.Is(err, ErrNotFound) {
		t.Fatal("user:2 should be deleted")
	}
	var n int
	if err := r.Get(ctx, "order:1", &n); err != nil {
		t.Fatal("order:1 should survive")
	}
	if err := r.Delete(ctx, "order:1"); err != nil {
		t.Fatal(err)
	}
}

func TestIntegrationGetOrLoadStampede(t *testing.T) {
	r := openTest(t, GoRedisConfig{})
	var calls atomic.Int32
	load := func(ctx context.Context) (user, error) {
		calls.Add(1)
		time.Sleep(100 * time.Millisecond)
		return user{7, "Cara"}, nil
	}

	var wg sync.WaitGroup
	errs := make(chan error, 50)
	for range 50 {
		wg.Go(func() {
			u, err := Remember(context.Background(), r, "user:7", time.Minute, load)
			if err == nil && u.Name != "Cara" {
				err = fmt.Errorf("got %+v", u)
			}
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("loader called %d times, want 1", calls.Load())
	}
	if _, err := Remember(context.Background(), r, "user:7", time.Minute, load); err != nil || calls.Load() != 1 {
		t.Fatal("second call should hit the cache")
	}
}

func TestIntegrationGetOrLoadNotFound(t *testing.T) {
	r := openTest(t, GoRedisConfig{NotFoundTTL: time.Minute})
	var calls atomic.Int32
	load := func(ctx context.Context) (user, error) {
		calls.Add(1)
		return user{}, ErrNotFound
	}
	for range 3 {
		if _, err := Remember(context.Background(), r, "user:404", time.Minute, load); !errors.Is(err, ErrNotFound) {
			t.Fatalf("got %v, want ErrNotFound", err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("loader called %d times; miss should be cached", calls.Load())
	}

	boom := errors.New("db down")
	_, err := Remember(context.Background(), r, "user:err", time.Minute, func(ctx context.Context) (user, error) { return user{}, boom })
	if !errors.Is(err, boom) {
		t.Fatalf("got %v, want loader error", err)
	}
}

func TestIntegrationLock(t *testing.T) {
	r := openTest(t, GoRedisConfig{})
	ctx := context.Background()

	l, err := r.TryLock(ctx, "job", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.TryLock(ctx, "job", time.Second); !errors.Is(err, ErrLockNotAcquired) {
		t.Fatalf("second TryLock: %v", err)
	}
	if err := l.Refresh(ctx, 2*time.Second); err != nil {
		t.Fatal(err)
	}

	// Lock waits until the holder releases.
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = l.Unlock(ctx)
	}()
	wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	l2, err := r.Lock(wctx, "job", 300*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Unlock(ctx); !errors.Is(err, ErrLockLost) {
		t.Fatalf("old holder Unlock: %v, want ErrLockLost", err)
	}

	time.Sleep(400 * time.Millisecond) // l2 expires
	if err := l2.Unlock(ctx); !errors.Is(err, ErrLockLost) {
		t.Fatalf("expired Unlock: %v, want ErrLockLost", err)
	}

	l3, _ := r.TryLock(ctx, "held", time.Minute)
	defer l3.Unlock(ctx)
	short, cancel2 := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel2()
	if _, err := r.Lock(short, "held", time.Minute); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Lock on held key: %v", err)
	}
}

func TestIntegrationRateLimit(t *testing.T) {
	r := openTest(t, GoRedisConfig{})
	ctx := context.Background()
	for i := range 3 {
		res, err := r.Allow(ctx, "ip:1", 3, 500*time.Millisecond)
		if err != nil || !res.Allowed || res.Remaining != 2-i {
			t.Fatalf("hit %d: %+v, %v", i, res, err)
		}
	}
	res, _ := r.Allow(ctx, "ip:1", 3, 500*time.Millisecond)
	if res.Allowed || res.RetryAfter <= 0 || res.RetryAfter > 500*time.Millisecond {
		t.Fatalf("4th hit: %+v", res)
	}
	if other, _ := r.Allow(ctx, "ip:2", 3, 500*time.Millisecond); !other.Allowed {
		t.Fatal("other key should have its own limit")
	}
	time.Sleep(res.RetryAfter + 20*time.Millisecond)
	if res, _ := r.Allow(ctx, "ip:1", 3, 500*time.Millisecond); !res.Allowed {
		t.Fatalf("after window: %+v", res)
	}
}

func TestIntegrationIdempotent(t *testing.T) {
	r := openTest(t, GoRedisConfig{})
	ctx := context.Background()
	var calls atomic.Int32
	fn := func(ctx context.Context) (any, error) {
		calls.Add(1)
		return map[string]int{"order": 42}, nil
	}

	var out map[string]int
	replayed, err := r.Idempotent(ctx, "pay:abc", time.Minute, &out, fn)
	if err != nil || replayed || out["order"] != 42 {
		t.Fatalf("first: %v %v %v", replayed, out, err)
	}
	out = nil
	replayed, err = r.Idempotent(ctx, "pay:abc", time.Minute, &out, fn)
	if err != nil || !replayed || out["order"] != 42 || calls.Load() != 1 {
		t.Fatalf("replay: %v %v %v calls=%d", replayed, out, err, calls.Load())
	}

	// In progress.
	started, release := make(chan struct{}), make(chan struct{})
	go r.Idempotent(ctx, "pay:slow", time.Minute, nil, func(ctx context.Context) (any, error) {
		close(started)
		<-release
		return 1, nil
	})
	<-started
	if _, err := r.Idempotent(ctx, "pay:slow", time.Minute, nil, fn); !errors.Is(err, ErrInProgress) {
		t.Fatalf("concurrent: %v, want ErrInProgress", err)
	}
	close(release)

	// Failure and panic release the key for a retry.
	if _, err := r.Idempotent(ctx, "pay:fail", time.Minute, nil, func(ctx context.Context) (any, error) { return nil, errors.New("declined") }); err == nil {
		t.Fatal("expected error")
	}
	func() {
		defer func() { _ = recover() }()
		_, _ = r.Idempotent(ctx, "pay:panic", time.Minute, nil, func(ctx context.Context) (any, error) { panic("boom") })
	}()
	for _, k := range []string{"pay:fail", "pay:panic"} {
		if replayed, err := r.Idempotent(ctx, k, time.Minute, nil, fn); err != nil || replayed {
			t.Fatalf("%s retry: %v %v", k, replayed, err)
		}
	}
}

func TestIntegrationPubSub(t *testing.T) {
	r := openTest(t, GoRedisConfig{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan Message, 2)
	done := make(chan error, 1)
	go func() {
		done <- r.Subscribe(ctx, func(ctx context.Context, m Message) error {
			if string(m.Payload) == `"panic"` {
				panic("handler panic must not stop the subscriber")
			}
			got <- m
			return nil
		}, "events")
	}()

	// Publish until the subscription is live (Subscribe confirms asynchronously).
	deadline := time.After(3 * time.Second)
	for {
		n, _ := r.Client().PubSubNumSub(ctx, r.Key("events")).Result()
		if n[r.Key("events")] > 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("subscriber never connected")
		case <-time.After(20 * time.Millisecond):
		}
	}
	_ = r.Publish(ctx, "events", "panic")
	_ = r.Publish(ctx, "events", user{1, "Ann"})
	select {
	case m := <-got:
		var u user
		if m.Channel != "events" || m.Decode(&u) != nil || u.Name != "Ann" {
			t.Fatalf("message %+v", m)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no message")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestIntegrationStreams(t *testing.T) {
	r := openTest(t, GoRedisConfig{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for i := range 4 {
		if _, err := r.Produce(ctx, "jobs", user{i, "job"}, WithMaxLen(1000)); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	attempts := map[int]int{}
	ok := make(chan int, 10)
	cfg := ConsumerConfig{
		Stream: "jobs", Group: "workers", Concurrency: 2,
		Block: 200 * time.Millisecond, RetryAfter: 300 * time.Millisecond, MaxDeliveries: 3,
	}
	cctx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- r.Consume(cctx, cfg, func(ctx context.Context, m StreamMessage) error {
			var u user
			if err := m.Decode(&u); err != nil {
				return err
			}
			mu.Lock()
			attempts[u.ID]++
			mu.Unlock()
			switch u.ID {
			case 1: // fails once, then succeeds on retry
				if m.Deliveries == 1 {
					return errors.New("transient")
				}
			case 2: // always fails -> dead letter
				return errors.New("permanent")
			case 3: // panics once
				if m.Deliveries == 1 {
					panic("boom")
				}
			}
			ok <- u.ID
			return nil
		})
	}()

	seen := map[int]bool{}
	for len(seen) < 3 {
		select {
		case id := <-ok:
			seen[id] = true
		case <-ctx.Done():
			t.Fatalf("timed out; processed %v", seen)
		}
	}

	// Wait for job 2 to reach the dead-letter stream.
	dead := r.Key("jobs:dead")
	for {
		n, _ := r.Client().XLen(ctx, dead).Result()
		if n == 1 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("job 2 never dead-lettered")
		case <-time.After(50 * time.Millisecond):
		}
	}
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	entries, _ := r.Client().XRange(ctx, dead, "-", "+").Result()
	e := entries[0].Values
	if e["error"] != "permanent" || e["deliveries"] != "3" || e["data"] != `{"ID":2,"Name":"job"}` {
		t.Fatalf("dead letter entry %v", e)
	}
	mu.Lock()
	defer mu.Unlock()
	if attempts[0] != 1 || attempts[1] != 2 || attempts[2] != 3 || attempts[3] != 2 {
		t.Fatalf("attempts %v", attempts)
	}
	pending, _ := r.Client().XPending(ctx, r.Key("jobs"), "workers").Result()
	if pending.Count != 0 {
		t.Fatalf("%d messages still pending", pending.Count)
	}
}
