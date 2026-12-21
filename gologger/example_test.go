package gologger_test

import (
	"context"
	"fmt"
	"net/url"

	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
)

func ExampleNew() {
	log := gologger.New( // also sets gologger.Logger
		gologger.SetServiceName("orders-api"),
		gologger.SetIsProduction(true),
		gologger.SetFileOutput(false), // stdout only, for containers
		gologger.SetFields(map[string]any{"region": "ap-southeast-1"}),
	)
	defer log.Sync()

	log.Named("orders").Info("order created", zap.String("orderId", "42"), zap.Int("items", 3))
}

func ExampleSetFallback() {
	// Stdout only, JSON, and one service name for every package's logs.
	gologger.SetFallback(
		gologger.SetFileOutput(false),
		gologger.SetIsProduction(true),
		gologger.SetServiceName("orders-api"),
	)
	defer gologger.SetFallback() // restore the defaults
	// ... open clients with a nil logger
}

func ExampleCtx() {
	showOrder := func(c fiber.Ctx) error {
		// Ctx uses the global logger set by gologger.New.
		gologger.Ctx(c.Context()).Info("showing order", zap.String("orderId", c.Params("id")))
		return c.SendStatus(fiber.StatusOK)
	}
	_ = showOrder
}

// FromContext adds the context fields to a logger you hold, such as one built
// with NewLogger, which does not set the global logger.
func ExampleFromContext() {
	base := gologger.NewLogger(gologger.SetServiceName("orders-api"), gologger.SetFileOutput(false))

	ctx := gologger.WithRequestID(context.Background(), "req-123")
	ctx = gologger.WithFields(ctx, zap.String("tenant", "acme"))

	gologger.FromContext(ctx, base).Info("order created") // has requestId and tenant
}

func ExampleRedactURL() {
	u, _ := url.Parse("https://api.example.com/orders?page=2&token=s3cr3t&sig=abc")
	fmt.Println(gologger.RedactURL(u, gologger.RedactBodyKeys("sig")))
	// Output: https://api.example.com/orders?page=2&sig=%5BREDACTED%5D&token=%5BREDACTED%5D
}
