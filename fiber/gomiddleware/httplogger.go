package gomiddleware

import (
	"time"

	"github.com/the-lanky/go-utils/v3/gologger"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

// HttpRequestLog is a struct that represents the request log.
type HttpRequestLog struct {
	LogType   string              `json:"logType"`
	Host      string              `json:"host"`
	Path      string              `json:"path"`
	IP        string              `json:"ip"`
	Query     *string             `json:"query"`
	ReqBody   *string             `json:"reqBody"`
	Method    string              `json:"method"`
	RequestID string              `json:"requestId"`
	Headers   map[string][]string `json:"headers"`
	Time      time.Time           `json:"time"`
}

// HttpResponseLog is a struct that represents the response log.
type HttpResponseLog struct {
	HttpRequestLog
	Status  int       `json:"status"`
	ResBody *string   `json:"resBody"`
	Time    time.Time `json:"time"`
}

// HttpLogger logs every request and its response. Sensitive headers, query
// parameters and JSON body keys are masked and bodies are cut; opts add to
// those defaults (see gologger.HTTPOption).
func HttpLogger(log *zap.Logger, opts ...gologger.HTTPOption) fiber.Handler {
	if log == nil {
		log = gologger.NewLogger(
			gologger.SetServiceName("HttpLogger"),
		)
	}
	log = log.Named("HttpLogger")

	fn := func(c fiber.Ctx) error {
		gologger.CreateLogger(
			c,
			"request",
			log,
			nil,
			nil,
			nil,
			opts...,
		)
		resErr := c.Next()
		gologger.CreateLogger(
			c,
			"response",
			log,
			nil,
			nil,
			nil,
			opts...,
		)
		return resErr
	}
	return fn
}
