package gorabbit

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rabbitmq/amqp091-go"
	"go.uber.org/zap"
)

func TestRetryInterval(t *testing.T) {
	tests := []struct {
		name string
		opt  GoRabbitPublisherOption
		want time.Duration
	}{
		{"default", GoRabbitPublisherOption{}, 2 * time.Second},
		{"RetryInterval", GoRabbitPublisherOption{RetryInterval: 300 * time.Millisecond}, 300 * time.Millisecond},
		{"deprecated RetryDelay", GoRabbitPublisherOption{RetryDelay: 500}, 500 * time.Millisecond},
		{"RetryInterval wins", GoRabbitPublisherOption{RetryInterval: time.Second, RetryDelay: 500}, time.Second},
		{"negative uses default", GoRabbitPublisherOption{RetryInterval: -1, RetryDelay: -1}, 2 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.opt.retryInterval(); got != tt.want {
				t.Fatalf("retryInterval() = %v, want %v", got, tt.want)
			}
		})
	}
}

// closedClient returns a client whose every publish attempt fails at once
// with amqp091.ErrClosed, so only retries and timeouts decide how long
// Publish takes.
func closedClient(publishTimeout time.Duration) *Client {
	lifetime, cancel := context.WithCancel(context.Background())
	cancel()
	return &Client{
		log: zap.NewNop(), cr: initCrypto(""), lifetime: lifetime,
		settings: settings{exchange: defaultExchange, publishTimeout: publishTimeout},
	}
}

func TestPublishDoesNotRetryEncodeErrors(t *testing.T) {
	r := closedClient(time.Minute)
	start := time.Now()
	err := r.Publish(context.Background(), GoRabbitPublisherOption{
		Topic: "t", Message: make(chan int), // JSON can't encode a channel
		Retries: 3, RetryInterval: time.Second,
	})
	if err == nil || errors.Is(err, amqp091.ErrClosed) {
		t.Fatalf("err = %v, want an encode error", err)
	}
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Fatalf("Publish took %v: an encode error must not be retried", took)
	}
}

func TestPublishRetriesAttempts(t *testing.T) {
	r := closedClient(0)
	start := time.Now()
	err := r.Publish(context.Background(), GoRabbitPublisherOption{
		Topic: "t", Message: "x", Retries: 3, RetryInterval: 50 * time.Millisecond,
	})
	if !errors.Is(err, amqp091.ErrClosed) {
		t.Fatalf("err = %v, want ErrClosed after the last attempt", err)
	}
	// 3 attempts means 2 waits.
	if took := time.Since(start); took < 100*time.Millisecond {
		t.Fatalf("Publish took %v, want at least two 50ms waits", took)
	}
}

func TestPublishTimeout(t *testing.T) {
	r := closedClient(100 * time.Millisecond)
	start := time.Now()
	err := r.Publish(context.Background(), GoRabbitPublisherOption{
		Topic: "t", Message: "x", Retries: 10, RetryInterval: time.Second,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if took := time.Since(start); took > 900*time.Millisecond {
		t.Fatalf("Publish took %v, want it stopped by the 100ms publish timeout", took)
	}
}

func TestPublishTimeoutZeroUsesCallerContext(t *testing.T) {
	r := closedClient(0)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	err := r.Publish(ctx, GoRabbitPublisherOption{
		Topic: "t", Message: "x", Retries: 10, RetryInterval: time.Second,
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the caller's DeadlineExceeded", err)
	}
}

func TestOpenRejectsNegativePublishTimeout(t *testing.T) {
	_, err := Open(context.Background(), GoRabbitConfiguration{Host: "127.0.0.1", Port: "1"}, zap.NewNop(),
		WithPublishTimeout(-time.Second))
	if err == nil || err.Error() != "gorabbit: publish timeout must be nonnegative" {
		t.Fatalf("err = %v, want the publish timeout error", err)
	}
}
