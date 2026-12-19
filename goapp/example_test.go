package goapp_test

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http/httptest"
	"os"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/db/gopostgres"
	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/goconfig"
	"github.com/the-lanky/go-utils/v3/gologger"
	"github.com/the-lanky/go-utils/v3/goredis"
	"go.uber.org/zap"
)

func ExampleNew() {
	app := goapp.New(goapp.Config{Name: "orders", Port: 8080}, zap.NewNop())
	app.Fiber().Get("/orders", func(c fiber.Ctx) error {
		return c.JSON([]string{})
	})

	// app.Run() would listen on :8080 and block until SIGTERM.
	res, _ := app.Fiber().Test(httptest.NewRequest("GET", "/healthz", nil))
	body, _ := io.ReadAll(res.Body)
	fmt.Println(res.StatusCode, string(body))
	// Output: 200 {"status":"ok"}
}

type Config struct {
	App   goapp.Config                       `mapstructure:"app"`
	DB    gopostgres.GoPostgresConfiguration `mapstructure:"db"`
	Redis goredis.GoRedisConfig              `mapstructure:"redis"`
}

// A complete service: config, logger, resources, a worker and routes.
func Example_service() {
	cfg := goconfig.MustLoad[Config]()
	prod := cfg.App.Env == "production"
	logger := gologger.New(gologger.SetServiceName(cfg.App.Name), gologger.SetIsProduction(prod))
	defer logger.Sync()

	ctx := context.Background()
	pg, err := gopostgres.Open(ctx, prod, cfg.DB, logger)
	if err != nil {
		logger.Fatal("postgres", zap.Error(err))
	}
	rdb, err := goredis.Open(ctx, cfg.Redis, logger)
	if err != nil {
		logger.Fatal("redis", zap.Error(err))
	}

	app := goapp.New(cfg.App, logger)
	app.Register("postgres", pg) // pinged by /readyz, closed on shutdown
	app.Register("redis", rdb)
	app.Background("emails", func(ctx context.Context) error {
		return rdb.Consume(ctx, goredis.ConsumerConfig{Stream: "emails", Group: "mailer"},
			func(ctx context.Context, m goredis.StreamMessage) error { return nil })
	})
	app.Fiber().Get("/orders", func(c fiber.Ctx) error { return c.JSON([]string{}) })

	if err := app.Run(); err != nil {
		os.Exit(1)
	}
}

// RegisterFunc adds a resource that has no Ping or Close method of its own.
func ExampleApp_RegisterFunc() {
	app := goapp.New(goapp.Config{Name: "orders"}, nil)

	var cache map[string]string
	app.RegisterFunc("cache", nil, func(context.Context) error {
		cache = nil
		return nil
	})
	app.OnStart(func(ctx context.Context) error {
		cache = map[string]string{"warm": "yes"}
		return nil
	})
	app.Fiber().Get("/cache", func(c fiber.Ctx) error { return c.JSON(cache) })
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

func ExampleConfig() {
	cfg := goapp.Config{
		Name:            "orders",
		Env:             "production",
		Port:            8080,
		ShutdownDelay:   5 * time.Second,  // longer than the readiness probe period
		ShutdownTimeout: 20 * time.Second, // below terminationGracePeriodSeconds minus the delay
	}
	fmt.Println(cfg.Addr())
	// Output: :8080
}
