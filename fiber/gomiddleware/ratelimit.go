package gomiddleware

import (
	"context"
	"math"
	"strconv"
	"time"

	"github.com/the-lanky/go-utils/v3/gologger"
	"github.com/the-lanky/go-utils/v3/goredis"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

// RateLimiter is the part of goredis.GoRedis the middleware needs.
type RateLimiter interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (goredis.RateLimitResult, error)
}

// RateLimitConfig configures RateLimit.
type RateLimitConfig struct {
	Limit  int
	Window time.Duration
	// Name separates this limit's counters from other limits. Default "http".
	Name string
	// KeyFunc picks who is limited. Default: client IP.
	KeyFunc func(c fiber.Ctx) string
	// Skip bypasses the limit for a request when it returns true.
	Skip func(c fiber.Ctx) bool
	// FailClosed rejects requests with 503 when Redis errors. By default
	// requests are let through and the error is logged.
	FailClosed bool
	Log        *zap.Logger
}

// RateLimit allows cfg.Limit requests per key in any cfg.Window. It sets
// X-RateLimit-Limit and X-RateLimit-Remaining, and on rejection Retry-After
// with a 429 fiber.Error, which goerror's handler passes through.
//
//	auth := app.Group("/auth", gomiddleware.RateLimit(rdb, gomiddleware.RateLimitConfig{
//	    Name: "auth", Limit: 5, Window: time.Minute,
//	}))
//	auth.Post("/login", loginHandler)
func RateLimit(limiter RateLimiter, cfg RateLimitConfig) fiber.Handler {
	if cfg.Limit <= 0 || cfg.Window <= 0 {
		panic("gomiddleware: RateLimit needs a positive Limit and Window")
	}
	if cfg.Name == "" {
		cfg.Name = "http"
	}
	if cfg.KeyFunc == nil {
		cfg.KeyFunc = func(c fiber.Ctx) string { return c.IP() }
	}
	if cfg.Log == nil {
		cfg.Log = gologger.NewLogger(gologger.SetServiceName("RateLimit"))
	}
	log := cfg.Log.Named("RateLimit").With(zap.String("limiter", cfg.Name))

	return func(c fiber.Ctx) error {
		if cfg.Skip != nil && cfg.Skip(c) {
			return c.Next()
		}
		res, err := limiter.Allow(c.Context(), "ratelimit:"+cfg.Name+":"+cfg.KeyFunc(c), cfg.Limit, cfg.Window)
		if err != nil {
			gologger.FromContext(c.Context(), log).Error("rate limiter failed", zap.Error(err))
			if cfg.FailClosed {
				return fiber.ErrServiceUnavailable
			}
			return c.Next()
		}
		c.Set("X-RateLimit-Limit", strconv.Itoa(res.Limit))
		c.Set("X-RateLimit-Remaining", strconv.Itoa(res.Remaining))
		if !res.Allowed {
			c.Set(fiber.HeaderRetryAfter, strconv.Itoa(int(math.Ceil(res.RetryAfter.Seconds()))))
			return fiber.ErrTooManyRequests
		}
		return c.Next()
	}
}
