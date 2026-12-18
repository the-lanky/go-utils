package gomiddleware

import (
	"github.com/the-lanky/go-utils/v3/gologger"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// XRequestID is a constant that represents the request id header.
// It is used to represent the request id header.
const XRequestID string = "X-Request-ID"

// RequestID reads X-Request-ID or generates one, stores it in Locals and the
// response header, and adds a requestId field to c.Context(). Loggers taken
// with gologger.Ctx or gologger.FromContext from that context, and the
// packages of this module given that context, log the request ID.
func RequestID() fiber.Handler {
	fn := func(c fiber.Ctx) error {
		rqId := c.Get(XRequestID, "")
		if len(rqId) == 0 {
			rqId = uuid.New().String()
		}
		c.Locals(XRequestID, rqId)
		c.Set(XRequestID, rqId)
		c.SetContext(gologger.WithFields(c.Context(), zap.String("requestId", rqId)))
		return c.Next()
	}
	return fn
}
