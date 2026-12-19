package goerror

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

func newTestApp() *fiber.App {
	register()
	log := zap.NewNop()

	app := fiber.New(fiber.Config{ErrorHandler: NewErrorHandler(log)})
	app.Get("/unauthorized", func(c fiber.Ctx) error { return fiber.ErrUnauthorized })
	app.Get("/wrapped", func(c fiber.Ctx) error { return fmt.Errorf("bind: %w", fiber.ErrBadRequest) })
	app.Get("/app-error", func(c fiber.Ctx) error {
		return ComposeClientError(errNotFound, errors.New("record not found"))
	})
	app.Get("/plain", func(c fiber.Ctx) error { return errors.New("boom") })
	return app
}

type errBody struct {
	Message string `json:"message"`
	Code    uint   `json:"code"`
	Type    string `json:"type"`
}

func TestErrorHandler(t *testing.T) {
	cases := []struct {
		path       string
		wantStatus int
		wantMsg    string
		wantType   string
	}{
		// Fiber v3 stable no longer echoes the method and path in its 404 message.
		{"/no-such-route", http.StatusNotFound, "Not Found", "Not Found"},
		{"/unauthorized", http.StatusUnauthorized, "Unauthorized", "Unauthorized"},
		{"/wrapped", http.StatusBadRequest, "Bad Request", "Bad Request"},
		{"/app-error", http.StatusNotFound, "Data not found", "Not Found"},
		{"/plain", http.StatusInternalServerError, "An unknown error occurred", "Internal Server Error"},
	}

	app := newTestApp()
	for _, c := range cases {
		res, err := app.Test(httptest.NewRequest(http.MethodGet, c.path, nil))
		if err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
		var body errBody
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
			t.Fatalf("%s: decode: %v", c.path, err)
		}
		res.Body.Close()

		if res.StatusCode != c.wantStatus || body.Message != c.wantMsg || body.Type != c.wantType {
			t.Errorf("%s: got %d %+v, want %d %q %q", c.path, res.StatusCode, body, c.wantStatus, c.wantMsg, c.wantType)
		}
	}
}
