package goredis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"go.uber.org/zap"
)

// ErrInProgress means another call with the same idempotency key is still running.
var ErrInProgress = errors.New("goredis: idempotent operation in progress")

var pendingMarker = []byte("\x00goredis:pending")

// Idempotent runs fn at most once per key within ttl.
//
// The first caller claims the key, runs fn and stores its result as JSON for
// ttl; later callers get that result decoded into dest with replayed=true.
// While fn runs, other callers get ErrInProgress. If fn fails the claim is
// removed so the operation can be retried. dest may be nil if the result is
// not needed.
//
// Use it for retried POST requests (key = Idempotency-Key header) or for
// consumers that may see a message twice (key = message ID).
func (r *rds) Idempotent(ctx context.Context, key string, ttl time.Duration, dest any, fn func(ctx context.Context) (any, error)) (bool, error) {
	if ttl <= 0 {
		return false, errors.New("goredis: idempotency ttl must be positive")
	}
	full := r.Key(key)
	claimed, err := r.rdb.SetNX(ctx, full, pendingMarker, ttl).Result()
	if err != nil {
		return false, err
	}

	if !claimed {
		data, err := r.rdb.Get(ctx, full).Bytes()
		if errors.Is(err, redis.Nil) {
			// The holder failed and released the claim between our two calls.
			return false, ErrInProgress
		}
		if err != nil {
			return false, err
		}
		if bytes.Equal(data, pendingMarker) {
			return false, ErrInProgress
		}
		if dest != nil {
			if err := json.Unmarshal(data, dest); err != nil {
				return true, fmt.Errorf("goredis: decode %s: %w", key, err)
			}
		}
		return true, nil
	}

	// Release with a fresh context: the caller's may be what just ended.
	release := func() {
		if derr := r.rdb.Del(context.WithoutCancel(ctx), full).Err(); derr != nil {
			r.logger(ctx).Warn("release idempotency key failed", zap.String("key", full), zap.Error(derr))
		}
	}
	done := false
	defer func() {
		if !done {
			release() // fn panicked; let the panic continue after freeing the key
		}
	}()

	v, err := fn(ctx)
	done = true
	if err != nil {
		release()
		return false, err
	}
	data, err := json.Marshal(v)
	if err != nil {
		release()
		return false, fmt.Errorf("goredis: encode %s: %w", key, err)
	}
	if err := r.rdb.Set(context.WithoutCancel(ctx), full, data, ttl).Err(); err != nil {
		r.logger(ctx).Warn("store idempotent result failed", zap.String("key", full), zap.Error(err))
	}
	if dest != nil {
		if err := json.Unmarshal(data, dest); err != nil {
			return false, fmt.Errorf("goredis: decode %s: %w", key, err)
		}
	}
	return false, nil
}
