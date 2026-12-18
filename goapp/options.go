package goapp

import (
	"net"
	"os"

	"github.com/the-lanky/go-utils/v3/gologger"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
)

type settings struct {
	fiberConfig  *fiber.Config
	errorHandler fiber.ErrorHandler
	recover      bool
	requestID    bool
	httpLogger   bool
	httpLogOpts  []gologger.HTTPOption
	cors         *cors.Config
	middleware   []any
	livePath     string
	readyPath    string
	signals      []os.Signal
	listener     net.Listener
}

func defaultSettings() settings {
	return settings{
		recover:    true,
		requestID:  true,
		httpLogger: true,
		livePath:   "/healthz",
		readyPath:  "/readyz",
		signals:    defaultSignals,
	}
}

// Option changes how New builds the app.
type Option func(*settings)

// WithFiberConfig starts from c instead of an empty fiber.Config. goapp only
// fills AppName (from Config.Name) and ErrorHandler when c leaves them empty.
func WithFiberConfig(c fiber.Config) Option {
	return func(s *settings) { s.fiberConfig = &c }
}

// WithErrorHandler replaces goerror.NewErrorHandler.
func WithErrorHandler(h fiber.ErrorHandler) Option {
	return func(s *settings) { s.errorHandler = h }
}

// WithoutDefaultMiddleware turns off recover, RequestID and HttpLogger.
// The health routes stay; see WithHealthPaths.
func WithoutDefaultMiddleware() Option {
	return func(s *settings) { s.recover, s.requestID, s.httpLogger = false, false, false }
}

// WithoutRecover turns off panic recovery.
func WithoutRecover() Option { return func(s *settings) { s.recover = false } }

// WithoutRequestID turns off gomiddleware.RequestID.
func WithoutRequestID() Option { return func(s *settings) { s.requestID = false } }

// WithoutHTTPLogger turns off gomiddleware.HttpLogger.
func WithoutHTTPLogger() Option { return func(s *settings) { s.httpLogger = false } }

// WithHTTPLogOptions passes redaction options to HttpLogger and the default
// error handler.
func WithHTTPLogOptions(opts ...gologger.HTTPOption) Option {
	return func(s *settings) { s.httpLogOpts = append(s.httpLogOpts, opts...) }
}

// WithCORS adds Fiber's CORS middleware with c. Off by default.
func WithCORS(c cors.Config) Option {
	return func(s *settings) { s.cors = &c }
}

// WithMiddleware adds handlers after the default middleware, for every
// route. Accepts what fiber.App.Use accepts.
func WithMiddleware(handlers ...any) Option {
	return func(s *settings) { s.middleware = append(s.middleware, handlers...) }
}

// WithHealthPaths changes the liveness and readiness paths (default
// /healthz and /readyz). An empty path turns that route off.
func WithHealthPaths(live, ready string) Option {
	return func(s *settings) { s.livePath, s.readyPath = live, ready }
}

// WithSignals changes the signals Run stops on (default SIGINT, SIGTERM).
func WithSignals(sig ...os.Signal) Option {
	return func(s *settings) { s.signals = sig }
}

// WithListener serves on ln instead of listening on Config.Addr, for tests
// (net.Listen("tcp", "127.0.0.1:0")) or socket activation.
func WithListener(ln net.Listener) Option {
	return func(s *settings) { s.listener = ln }
}
