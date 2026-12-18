package goredis

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

// RateLimitResult is the outcome of Allow.
type RateLimitResult struct {
	Allowed   bool
	Limit     int
	Remaining int
	// RetryAfter is how long until the next hit would be allowed (0 if allowed).
	RetryAfter time.Duration
}

// slidingWindowScript keeps one sorted-set member per allowed hit, scored by
// the Redis server's time in microseconds, so app server clocks don't matter.
// KEYS[1] key; ARGV[1] limit; ARGV[2] window µs; ARGV[3] unique member suffix.
// Returns {allowed, remaining, retry_after_µs}.
var slidingWindowScript = redis.NewScript(`
local t = redis.call("TIME")
local now = tonumber(t[1]) * 1000000 + tonumber(t[2])
local limit = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
redis.call("ZREMRANGEBYSCORE", KEYS[1], "-inf", now - window)
local count = redis.call("ZCARD", KEYS[1])
if count < limit then
  redis.call("ZADD", KEYS[1], now, now .. "-" .. ARGV[3])
  redis.call("PEXPIRE", KEYS[1], math.ceil(window / 1000))
  return {1, limit - count - 1, 0}
end
local oldest = redis.call("ZRANGE", KEYS[1], 0, 0, "WITHSCORES")
local retry = window
if oldest[2] then
  retry = tonumber(oldest[2]) + window - now
end
return {0, 0, retry}`)

// Allow implements a sliding-window log limiter: at most limit hits in any
// window. Denied hits are not counted. Memory per key grows with limit, so it
// suits per-user or per-IP limits (login, OTP, API quotas) rather than limits
// in the hundreds of thousands.
func (r *rds) Allow(ctx context.Context, key string, limit int, window time.Duration) (RateLimitResult, error) {
	if limit <= 0 || window <= 0 {
		return RateLimitResult{}, errors.New("goredis: rate limit and window must be positive")
	}
	member, err := randomToken()
	if err != nil {
		return RateLimitResult{}, err
	}
	res, err := slidingWindowScript.Run(ctx, r.rdb, []string{r.Key(key)},
		limit, window.Microseconds(), member).Int64Slice()
	if err != nil {
		return RateLimitResult{}, err
	}
	return RateLimitResult{
		Allowed:    res[0] == 1,
		Limit:      limit,
		Remaining:  int(res[1]),
		RetryAfter: time.Duration(res[2]) * time.Microsecond,
	}, nil
}
