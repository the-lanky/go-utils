package goredis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/redis/go-redis/v9"

	"go.uber.org/zap"
)

// notFoundMarker is stored for a cached miss. JSON never starts with a NUL byte.
var notFoundMarker = []byte("\x00goredis:not-found")

func isNotFoundMarker(b []byte) bool { return bytes.Equal(b, notFoundMarker) }

// Remember is the typed form of GetOrLoad:
//
//	user, err := goredis.Remember(ctx, rdb, "user:"+id, 10*time.Minute,
//	    func(ctx context.Context) (User, error) { return repo.Find(ctx, id) })
func Remember[T any](ctx context.Context, r GoRedis, key string, ttl time.Duration, load func(ctx context.Context) (T, error)) (T, error) {
	var out T
	err := r.GetOrLoad(ctx, key, ttl, &out, func(ctx context.Context) (any, error) {
		return load(ctx)
	})
	return out, err
}

// GetOrLoad implements cache-aside with stampede protection.
//
// A Redis read error is logged and treated as a miss, so an outage slows the
// service down instead of failing it. While one caller loads a key the others
// for that key wait for its result; a caller whose ctx ends stops waiting,
// but the load carries on (without the cancellation) for the rest.
// If load returns ErrNotFound and NotFoundTTL is set, the miss is cached.
func (r *rds) GetOrLoad(ctx context.Context, key string, ttl time.Duration, dest any, load func(ctx context.Context) (any, error)) error {
	full := r.Key(key)
	data, err := r.rdb.Get(ctx, full).Bytes()
	switch {
	case err == nil:
		r.debugOp(ctx, "cache hit", zap.String("key", full))
		return decode(key, data, dest)
	case !errors.Is(err, redis.Nil):
		r.logger(ctx).Warn("cache read failed, loading from source", zap.String("key", full), zap.Error(err))
	}

	ch := r.flight.DoChan(full, func() (any, error) {
		lctx := context.WithoutCancel(ctx)
		// Another instance may have filled the key while we queued.
		if b, err := r.rdb.Get(lctx, full).Bytes(); err == nil {
			return b, nil
		}
		r.debugOp(ctx, "cache miss", zap.String("key", full))
		v, err := load(lctx)
		if errors.Is(err, ErrNotFound) {
			if r.conf.NotFoundTTL > 0 {
				r.store(lctx, full, notFoundMarker, r.jitter(r.conf.NotFoundTTL))
			}
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("goredis: encode %s: %w", key, err)
		}
		r.store(lctx, full, b, r.jitter(ttl))
		return b, nil
	})

	select {
	case <-ctx.Done():
		return ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return res.Err
		}
		return decode(key, res.Val.([]byte), dest)
	}
}

func (r *rds) store(ctx context.Context, key string, b []byte, ttl time.Duration) {
	if err := r.rdb.Set(ctx, key, b, ttl).Err(); err != nil {
		r.logger(ctx).Warn("cache write failed", zap.String("key", key), zap.Error(err))
	}
}

// jitter spreads ttl by ±TTLJitter. ttl 0 (no expiry) is left alone.
func (r *rds) jitter(ttl time.Duration) time.Duration {
	f := r.conf.TTLJitter
	if f == 0 {
		f = 0.1
	}
	if f < 0 || ttl <= 0 {
		return ttl
	}
	if f > 1 {
		f = 1
	}
	spread := time.Duration(float64(ttl) * f)
	if spread <= 0 {
		return ttl
	}
	d := ttl - spread + rand.N(2*spread+1)
	if d < time.Millisecond {
		d = time.Millisecond
	}
	return d
}
