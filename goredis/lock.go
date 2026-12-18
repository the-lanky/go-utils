package goredis

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"

	"go.uber.org/zap"
)

var (
	// ErrLockNotAcquired means another holder has the lock.
	ErrLockNotAcquired = errors.New("goredis: lock not acquired")
	// ErrLockLost means the lock expired or was taken over before Unlock or Refresh.
	ErrLockLost = errors.New("goredis: lock lost")
)

// The scripts only touch the key if it still holds our token, so a holder whose
// lock expired can't release or extend someone else's.
var (
	unlockScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("DEL", KEYS[1])
end
return 0`)
	refreshScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
  return redis.call("PEXPIRE", KEYS[1], ARGV[2])
end
return 0`)
)

// Lock is a held distributed lock. It expires after its TTL unless refreshed,
// so a crashed holder can't block others forever.
type Lock struct {
	rdb   redis.UniversalClient
	key   string
	token string
}

// Key returns the full Redis key of the lock.
func (l *Lock) Key() string { return l.key }

// Unlock releases the lock if it is still ours, else returns ErrLockLost.
func (l *Lock) Unlock(ctx context.Context) error {
	n, err := unlockScript.Run(ctx, l.rdb, []string{l.key}, l.token).Int()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrLockLost
	}
	return nil
}

// Refresh resets the lock's TTL if it is still ours, else returns ErrLockLost.
// Call it from long jobs before the TTL runs out.
func (l *Lock) Refresh(ctx context.Context, ttl time.Duration) error {
	n, err := refreshScript.Run(ctx, l.rdb, []string{l.key}, l.token, ttl.Milliseconds()).Int()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrLockLost
	}
	return nil
}

func (r *rds) TryLock(ctx context.Context, key string, ttl time.Duration) (*Lock, error) {
	token, err := randomToken()
	if err != nil {
		return nil, err
	}
	full := r.Key(key)
	ok, err := r.rdb.SetNX(ctx, full, token, ttl).Result()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrLockNotAcquired
	}
	r.debugOp(ctx, "locked", zap.String("key", full))
	return &Lock{rdb: r.rdb, key: full, token: token}, nil
}

func (r *rds) Lock(ctx context.Context, key string, ttl time.Duration) (*Lock, error) {
	wait := 10 * time.Millisecond
	for {
		l, err := r.TryLock(ctx, key, ttl)
		if !errors.Is(err, ErrLockNotAcquired) {
			return l, err
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
		if wait < 500*time.Millisecond {
			wait *= 2
		}
	}
}

func randomToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
