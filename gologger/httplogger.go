package gologger

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

// HttpLogger is the struct that will be used to log http request
type HttpLogger struct {
	LogType     string              `json:"logType"`
	RequestID   string              `json:"requestId"`
	IP          string              `json:"ip"`
	Method      string              `json:"method"`
	Host        string              `json:"host"`
	Path        string              `json:"path"`
	Query       *string             `json:"query"`
	FullPath    string              `json:"fullPath"`
	RequestBody *string             `json:"requestBody"`
	Headers     map[string][]string `json:"headers"`
	Time        time.Time           `json:"time"`
}

// HttpResponseLogger is the struct that will be used to log http response
type HttpResponseLogger struct {
	HttpLogger
	Status       int       `json:"status"`
	ResponseBody *string   `json:"responseBody"`
	Time         time.Time `json:"time"`
}

// HttpErrorLogger is the struct that will be used to log http error
type HttpErrorLogger struct {
	HttpLogger
	Status       int       `json:"status"`
	ResponseBody any       `json:"responseBody"`
	ErrorMessage any       `json:"errorMessage"`
	ErrorStack   any       `json:"errorStack"`
	Time         time.Time `json:"time"`
}

// CreateLogger logs one HTTP request, response or error. The record goes in
// the "http" field; the message is "http request", "http response" or
// "http error". The entry also carries the fields stored in c.Context(),
// such as requestId.
//
// Sensitive headers, query parameters and JSON body keys are masked and
// bodies are cut to 4096 bytes; opts add to those defaults.
func CreateLogger(
	c fiber.Ctx,
	logType string,
	log *zap.Logger,
	httpError any,
	errorMessage any,
	errorStack any,
	opts ...HTTPOption,
) {
	cfg := newHTTPLogConfig(opts)
	// The caller would always be this function, so leave it out.
	log = FromContext(c.Context(), log).WithOptions(zap.WithCaller(false))

	var (
		host    string
		path    string
		ip      string
		method  string
		query   *string
		body    *string
		resBody *string
		headers map[string][]string
	)

	ip = c.IP()
	req := c.Request()
	method = c.Method()
	headers = cfg.redactHeaders(c.GetReqHeaders())
	host = string(req.Host())
	path = string(req.URI().Path())
	reqIdVal := c.Locals(fiber.HeaderXRequestID)
	var reqId string
	if s, ok := reqIdVal.(string); ok {
		reqId = s
	}

	fullPath := string(req.URI().Scheme()) + "://" + host + path
	if qs := req.URI().QueryString(); len(qs) > 0 {
		_q := cfg.redactQuery(string(qs))
		query = &_q
		fullPath += "?" + _q
	}

	body = cfg.body(req.Body())

	_log := HttpLogger{
		LogType:     "request",
		Host:        host,
		Path:        path,
		IP:          ip,
		Query:       query,
		FullPath:    fullPath,
		RequestBody: body,
		Method:      method,
		RequestID:   reqId,
		Headers:     headers,
		Time:        time.Now(),
	}

	switch logType {
	case "request":
		log.Info("http request", zap.Any("http", _log))
	case "response":
		resBody = cfg.body(c.Response().Body())
		_resLog := HttpResponseLogger{
			HttpLogger:   _log,
			Status:       c.Response().StatusCode(),
			ResponseBody: resBody,
			Time:         time.Now(),
		}
		_resLog.LogType = "response"
		log.Info("http response", zap.Any("http", _resLog))
	case "error":
		_resLog := HttpErrorLogger{
			HttpLogger:   _log,
			Status:       c.Response().StatusCode(),
			ResponseBody: httpError,
			ErrorMessage: errorMessage,
			ErrorStack:   errorStack,
			Time:         time.Now(),
		}
		_resLog.LogType = "error"
		log.Error("http error", zap.Any("http", _resLog))
	default:
		log.Info("http request", zap.Any("http", _log))
	}
}
