package gomiddleware

import (
	"net/http/httptest"
	"testing"

	"github.com/the-lanky/go-utils/v3/gologger"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestRequestIDReachesEveryLog(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	log := zap.New(core)

	app := fiber.New()
	app.Use(RequestID(), HttpLogger(log))
	app.Get("/", func(c fiber.Ctx) error {
		if got := gologger.RequestID(c.Context()); got != "req-42" {
			t.Errorf("context request ID = %q", got)
		}
		gologger.FromContext(c.Context(), log.Named("orders")).Info("handler")
		return c.SendString("ok")
	})

	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set(XRequestID, "req-42")
	if _, err := app.Test(req); err != nil {
		t.Fatal(err)
	}

	entries := logs.All()
	if len(entries) != 3 {
		t.Fatalf("want request, handler and response logs, got %d", len(entries))
	}
	for _, e := range entries {
		if got := e.ContextMap()["requestId"]; got != "req-42" {
			t.Errorf("%q: requestId = %v", e.Message, got)
		}
	}
}
