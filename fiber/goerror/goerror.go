package goerror

import (
	"errors"

	"github.com/the-lanky/go-utils/v3/gologger"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

// NewErrorHandler returns a Fiber error handler that maps err to a JSON
// error response and logs it. opts control HTTP log redaction (see
// gologger.HTTPOption).
func NewErrorHandler(log *zap.Logger, opts ...gologger.HTTPOption) func(c fiber.Ctx, err error) error {
	if log == nil {
		log = gologger.NewLogger(
			gologger.SetServiceName("GoError"),
		)
	}
	log = log.Named("GoError")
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
			opts...,
		)

		return c.JSON(httpErr)
	}
	return fn
}
