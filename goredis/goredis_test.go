package goredis

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestUniversalOptions(t *testing.T) {
	t.Run("addr fields", func(t *testing.T) {
		uo, err := universalOptions(GoRedisConfig{Addr: "localhost:6379", Username: "app", Password: "s3cret", Database: 2, TLS: true, PoolSize: 7})
		if err != nil {
			t.Fatal(err)
		}
		if len(uo.Addrs) != 1 || uo.Addrs[0] != "localhost:6379" || uo.DB != 2 || uo.Username != "app" || uo.PoolSize != 7 {
			t.Fatalf("unexpected options: %+v", uo)
		}
		if uo.TLSConfig == nil {
			t.Fatal("TLS not set")
		}
	})
	t.Run("url wins", func(t *testing.T) {
		uo, err := universalOptions(GoRedisConfig{URL: "rediss://u:p%40ss@cache:6380/3", Addr: "ignored:1"})
		if err != nil {
			t.Fatal(err)
		}
		if uo.Addrs[0] != "cache:6380" || uo.DB != 3 || uo.Username != "u" || uo.Password != "p@ss" || uo.TLSConfig == nil {
			t.Fatalf("unexpected options: %+v", uo)
		}
	})
	t.Run("cluster addrs", func(t *testing.T) {
		uo, _ := universalOptions(GoRedisConfig{Addrs: []string{"a:1", "b:2"}})
		if got := describeTarget(uo); got != "cluster redis://a:1,b:2" {
			t.Fatalf("describeTarget = %q", got)
		}
	})
	t.Run("no address", func(t *testing.T) {
		if _, err := universalOptions(GoRedisConfig{}); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("bad url", func(t *testing.T) {
		if _, err := universalOptions(GoRedisConfig{URL: "http://x"}); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestDescribeTargetHidesPassword(t *testing.T) {
	uo, _ := universalOptions(GoRedisConfig{URL: "redis://u:topsecret@h:6379/1"})
	got := describeTarget(uo)
	if strings.Contains(got, "topsecret") || got != "redis://h:6379/1" {
		t.Fatalf("describeTarget = %q", got)
	}
}

func TestKeyPrefix(t *testing.T) {
	for prefix, want := range map[string]string{"": "user:1", "orders": "orders:user:1", "orders:": "orders:user:1"} {
		r := &rds{prefix: normalisePrefix(prefix)}
		if got := r.Key("user", "1"); got != want {
			t.Errorf("prefix %q: Key = %q, want %q", prefix, got, want)
		}
	}
}

func TestJitter(t *testing.T) {
	r := &rds{}
	ttl := 10 * time.Minute
	for range 1000 {
		d := r.jitter(ttl)
		if d < 9*time.Minute || d > 11*time.Minute {
			t.Fatalf("jitter %s outside ±10%%", d)
		}
	}
	r.conf.TTLJitter = -1
	if r.jitter(ttl) != ttl {
		t.Fatal("negative TTLJitter should disable jitter")
	}
	r.conf.TTLJitter = 0.5
	if r.jitter(0) != 0 {
		t.Fatal("ttl 0 (no expiry) must stay 0")
	}
}

func TestDecodeNotFoundMarker(t *testing.T) {
	var v any
	if err := decode("k", notFoundMarker, &v); err != ErrNotFound {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}

func TestErrNotFoundMatchesRedisNil(t *testing.T) {
	if !errors.Is(ErrNotFound, redis.Nil) || !errors.Is(fmt.Errorf("wrap: %w", ErrNotFound), ErrNotFound) {
		t.Fatal("ErrNotFound must match itself and redis.Nil")
	}
	if errors.Is(redis.Nil, ErrNotFound) {
		t.Fatal("redis.Nil should not be reported as ErrNotFound")
	}
}

func TestPayload(t *testing.T) {
	if got := string(payload(map[string]any{"data": `{"a":1}`})); got != `{"a":1}` {
		t.Fatalf("payload = %s", got)
	}
	if got := string(payload(map[string]any{"a": "1"})); got != `{"a":"1"}` {
		t.Fatalf("payload without data field = %s", got)
	}
}

func TestConsumerDefaults(t *testing.T) {
	if _, err := (ConsumerConfig{Stream: "s"}).withDefaults(); err == nil {
		t.Fatal("expected error without Group")
	}
	c, err := ConsumerConfig{Stream: "jobs", Group: "workers"}.withDefaults()
	if err != nil {
		t.Fatal(err)
	}
	if c.Consumer == "" || c.Concurrency != 1 || c.BatchSize != 10 || c.MaxDeliveries != 5 ||
		c.DeadLetterStream != "jobs:dead" || c.StartID != "0" || c.RetryAfter != 30*time.Second {
		t.Fatalf("unexpected defaults: %+v", c)
	}
}
