package goerror

import (
	"errors"

	"github.com/the-lanky/go-utils/v2/gologger"

	"github.com/gofiber/fiber/v3"
	"github.com/sirupsen/logrus"
)

// NewErrorHandler is a function that handles the error.
// It takes a fiber.Ctx and an error and returns an error.
// This is used to handle the error.
func NewErrorHandler(log *logrus.Logger) func(c fiber.Ctx, err error) error {
	if log == nil {
		log = gologger.NewLogger(
			gologger.SetServiceName("GoError"),
		)
	}
	fn := func(c fiber.Ctx, err error) error {
		var (
			httpErr GoFiberErrorHttp
			appErr  *GoFiberErrorCommon
			fiberEr *fiber.Error
		)
		switch {
		case errors.As(err, &appErr) && appErr != nil:
			httpErr = appErr.ToGoFiberErrorHttp()
		case errors.As(err, &fiberEr) && fiberEr != nil:
			httpErr = fromFiberError(fiberEr)
		default:
			httpErr = ComposeClientError(UNKNOWN_ERROR, err).ToGoFiberErrorHttp()
		}

		// Set the status first so the error log records the real one.
		c.Status(httpErr.StatusCode)

		gologger.CreateLogger(
			c,
			"error",
			log,
			httpErr,
			httpErr.ErrorMessage,
			httpErr.ErrorStack,
		)

		return c.JSON(httpErr)
	}
	return fn
}
