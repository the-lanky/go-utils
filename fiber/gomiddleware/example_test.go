package gomiddleware_test

import (
	"fmt"
	"net/http/httptest"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/the-lanky/go-utils/v3/fiber/goauth"
	"github.com/the-lanky/go-utils/v3/fiber/goerror"
	"github.com/the-lanky/go-utils/v3/fiber/gomiddleware"
	"github.com/the-lanky/go-utils/v3/gologger"
	"github.com/the-lanky/go-utils/v3/goredis"
	"go.uber.org/zap"
)

func ExampleHttpLogger() {
	log := zap.NewNop()
	opts := []gologger.HTTPOption{
		gologger.RedactHeaders("X-Session"),
		gologger.MaxBodyBytes(1024),
	}
	app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(log, opts...)})
	app.Use(gomiddleware.RequestID(), gomiddleware.HttpLogger(log, opts...))
	app.Get("/", func(c fiber.Ctx) error { return c.SendString(gologger.RequestID(c.Context())) })

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set(gomiddleware.XRequestID, "req-123")
	res, _ := app.Test(req)
	fmt.Println(res.Header.Get(gomiddleware.XRequestID))
	// Output: req-123
}

// A goredis.GoRedis client satisfies RateLimiter.
func ExampleRateLimit() {
	var rdb goredis.GoRedis // from goredis.Open
	var login fiber.Handler

	app := fiber.New()
	auth := app.Group("/auth", gomiddleware.RateLimit(rdb, gomiddleware.RateLimitConfig{
		Name: "auth", Limit: 5, Window: time.Minute,
	}))
	auth.Post("/login", login)
}

// Limit per user instead of per IP. Mount it after goauth.JWT.
func ExampleRateLimitConfig_keyFunc() {
	var limiter gomiddleware.RateLimiter
	cfg := gomiddleware.RateLimitConfig{
		Name: "api", Limit: 100, Window: time.Minute,
		KeyFunc: func(c fiber.Ctx) string {
			if claims, ok := goauth.Claims[jwt.MapClaims](c); ok {
				if sub, _ := claims.GetSubject(); sub != "" {
					return "user:" + sub
				}
			}
			return "ip:" + c.IP()
		},
		Skip: func(c fiber.Ctx) bool { return c.Path() == "/healthz" },
	}
	_ = gomiddleware.RateLimit(limiter, cfg)
}

var _ gomiddleware.RateLimiter = goredis.GoRedis(nil)
