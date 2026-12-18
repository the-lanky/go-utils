package gomiddleware

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/the-lanky/go-utils/v2/goredis"

	"github.com/gofiber/fiber/v3"
	"github.com/sirupsen/logrus"
)

type fakeLimiter struct {
	res     goredis.RateLimitResult
	err     error
	lastKey string
}

func (f *fakeLimiter) Allow(_ context.Context, key string, limit int, _ time.Duration) (goredis.RateLimitResult, error) {
	f.lastKey = key
	f.res.Limit = limit
	return f.res, f.err
}

func quietLog() *logrus.Logger {
	l := logrus.New()
	l.SetOutput(io.Discard)
	return l
}

func runLimited(t *testing.T, f *fakeLimiter, cfg RateLimitConfig) *httptest.ResponseRecorder {
	t.Helper()
	cfg.Log = quietLog()
	app := fiber.New()
	app.Use(RateLimit(f, cfg))
	app.Get("/", func(c fiber.Ctx) error { return c.SendString("ok") })
	resp, err := app.Test(httptest.NewRequest("GET", "/", nil))
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	rec.Code = resp.StatusCode
	for k, v := range resp.Header {
		rec.Header()[k] = v
	}
	return rec
}

func TestRateLimitAllows(t *testing.T) {
	f := &fakeLimiter{res: goredis.RateLimitResult{Allowed: true, Remaining: 4}}
	rec := runLimited(t, f, RateLimitConfig{Name: "login", Limit: 5, Window: time.Minute})
	if rec.Code != 200 || rec.Header().Get("X-RateLimit-Remaining") != "4" || rec.Header().Get("X-RateLimit-Limit") != "5" {
		t.Fatalf("code %d headers %v", rec.Code, rec.Header())
	}
	if f.lastKey != "ratelimit:login:0.0.0.0" {
		t.Fatalf("key %q", f.lastKey)
	}
}

func TestRateLimitRejects(t *testing.T) {
	f := &fakeLimiter{res: goredis.RateLimitResult{Allowed: false, RetryAfter: 1500 * time.Millisecond}}
	rec := runLimited(t, f, RateLimitConfig{Limit: 5, Window: time.Minute})
	if rec.Code != 429 || rec.Header().Get("Retry-After") != "2" {
		t.Fatalf("code %d headers %v", rec.Code, rec.Header())
	}
}

func TestRateLimitRedisDown(t *testing.T) {
	f := &fakeLimiter{err: errors.New("connection refused")}
	if rec := runLimited(t, f, RateLimitConfig{Limit: 5, Window: time.Minute}); rec.Code != 200 {
		t.Fatalf("fail open: code %d", rec.Code)
	}
	if rec := runLimited(t, f, RateLimitConfig{Limit: 5, Window: time.Minute, FailClosed: true}); rec.Code != 503 {
		t.Fatalf("fail closed: code %d", rec.Code)
	}
}

func TestRateLimitSkip(t *testing.T) {
	f := &fakeLimiter{res: goredis.RateLimitResult{Allowed: false}}
	rec := runLimited(t, f, RateLimitConfig{Limit: 1, Window: time.Minute, Skip: func(fiber.Ctx) bool { return true }})
	if rec.Code != 200 || f.lastKey != "" {
		t.Fatalf("skip: code %d key %q", rec.Code, f.lastKey)
	}
}
