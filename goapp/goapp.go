// Package goapp builds a Fiber app with the usual middleware, health checks
// and graceful shutdown, so a service's main only adds routes.
//
//	app := goapp.New(cfg.App, log)
//	app.Register("postgres", pg)
//	app.Register("redis", rdb)
//	app.Background("emails", func(ctx context.Context) error { return rdb.Consume(ctx, ...) })
//	app.Fiber().Get("/orders", h.List)
//	if err := app.Run(); err != nil { ... }
//
// Every default can be changed or turned off with an Option, and Fiber
// returns the plain *fiber.App, so goapp never stands between you and Fiber.
package goapp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/the-lanky/go-utils/v3/fiber/goerror"
	"github.com/the-lanky/go-utils/v3/fiber/gomiddleware"
	"github.com/the-lanky/go-utils/v3/gologger"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	recoverer "github.com/gofiber/fiber/v3/middleware/recover"
	"go.uber.org/zap"
)

// Config is the app's own configuration. Tags let goconfig (or Viper) fill
// it; zero values get the defaults below, so goconfig is not required.
type Config struct {
	Name string `mapstructure:"name" default:"app"`
	// Env is free text; "production" makes the default logger production.
	Env string `mapstructure:"env" default:"development"`
	// Host to listen on; empty listens on every interface.
	Host string `mapstructure:"host"`
	Port int    `mapstructure:"port" default:"8080"`
	// ShutdownTimeout bounds the whole shutdown after ShutdownDelay:
	// in-flight requests, background workers, hooks and closing resources.
	// Default 15s.
	ShutdownTimeout time.Duration `mapstructure:"shutdownTimeout" default:"15s"`
	// ShutdownDelay keeps serving, with /readyz failing, for this long after
	// a stop signal, so load balancers stop sending traffic first. Default 0.
	ShutdownDelay time.Duration `mapstructure:"shutdownDelay"`
	// ReadyTimeout bounds the resource pings of one /readyz call. Default 2s.
	ReadyTimeout time.Duration `mapstructure:"readyTimeout" default:"2s"`
}

func (c *Config) applyDefaults() {
	if c.Name == "" {
		c.Name = "app"
	}
	if c.Env == "" {
		c.Env = "development"
	}
	if c.Port == 0 {
		c.Port = 8080
	}
	if c.ShutdownTimeout <= 0 {
		c.ShutdownTimeout = 15 * time.Second
	}
	if c.ReadyTimeout <= 0 {
		c.ReadyTimeout = 2 * time.Second
	}
}

// Addr is the address Run listens on.
func (c Config) Addr() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }

type resource struct {
	name  string
	ping  func(context.Context) error
	close func(context.Context) error
}

type worker struct {
	name string
	fn   func(context.Context) error
}

// App is a Fiber app with health checks, registered resources, background
// workers and graceful shutdown.
type App struct {
	cfg   Config
	log   *zap.Logger
	fiber *fiber.App
	set   settings

	mu        sync.Mutex
	resources []resource
	workers   []worker
	onStart   []func(context.Context) error
	onStop    []func(context.Context) error

	ready    atomic.Bool
	started  atomic.Bool
	stopCh   chan struct{}
	stopOnce sync.Once

	shutdownOnce sync.Once
	shutdownDone chan struct{}
	shutdownErr  error

	listener     *drainListener
	workerCancel context.CancelFunc
	workerWG     sync.WaitGroup
	workerErr    chan error
	serveDone    chan error
}

// New builds the app. log may be nil: a logger is built from cfg.Name and
// cfg.Env without replacing gologger.Logger.
//
// Middleware, outermost first: recover, the health routes (so probes are not
// logged), RequestID, HttpLogger, CORS (only with WithCORS), then
// WithMiddleware's handlers. Errors go to goerror.NewErrorHandler.
func New(cfg Config, log *zap.Logger, opts ...Option) *App {
	cfg.applyDefaults()
	if log == nil {
		log = gologger.NewLogger(
			gologger.SetServiceName(cfg.Name),
			gologger.SetIsProduction(cfg.Env == "production"),
		)
	}

	s := defaultSettings()
	for _, o := range opts {
		o(&s)
	}

	a := &App{
		cfg:          cfg,
		log:          log.Named("GoApp"),
		set:          s,
		stopCh:       make(chan struct{}),
		shutdownDone: make(chan struct{}),
		workerErr:    make(chan error, 1),
	}

	fc := fiber.Config{}
	if s.fiberConfig != nil {
		fc = *s.fiberConfig
	}
	if fc.AppName == "" {
		fc.AppName = cfg.Name
	}
	if s.errorHandler != nil {
		fc.ErrorHandler = s.errorHandler
	} else if fc.ErrorHandler == nil {
		fc.ErrorHandler = goerror.NewErrorHandler(log, s.httpLogOpts...)
	}
	a.fiber = fiber.New(fc)

	if s.recover {
		a.fiber.Use(recoverer.New(recoverer.Config{
			EnableStackTrace: true,
			StackTraceHandler: func(c fiber.Ctx, e any) {
				gologger.FromContext(c.Context(), a.log).Error("panic in handler",
					zap.Any("panic", e), zap.String("path", c.Path()), zap.Stack("stack"))
			},
		}))
	}
	if s.livePath != "" {
		a.fiber.Get(s.livePath, a.handleLive)
	}
	if s.readyPath != "" {
		a.fiber.Get(s.readyPath, a.handleReady)
	}
	if s.requestID {
		a.fiber.Use(gomiddleware.RequestID())
	}
	if s.httpLogger {
		a.fiber.Use(gomiddleware.HttpLogger(log, s.httpLogOpts...))
	}
	if s.cors != nil {
		a.fiber.Use(cors.New(*s.cors))
	}
	for _, m := range s.middleware {
		a.fiber.Use(m)
	}
	return a
}

// Fiber returns the underlying Fiber app, for routes, groups and anything
// else Fiber offers.
func (a *App) Fiber() *fiber.App { return a.fiber }

// Config returns the app's configuration with defaults applied.
func (a *App) Config() Config { return a.cfg }

// Logger returns the logger the app was built with.
func (a *App) Logger() *zap.Logger { return a.log }

// Register adds a resource that /readyz pings and shutdown closes, in reverse
// registration order. r needs a Ping(ctx) error method, a Close method, or
// both; Close may be Close(ctx) error, Close() error or Close(). This fits
// the gopostgres and goredis clients as they are. For anything else use
// RegisterFunc. Register panics when r has neither method.
func (a *App) Register(name string, r any) {
	var res resource
	res.name = name
	if p, ok := r.(interface{ Ping(context.Context) error }); ok {
		res.ping = p.Ping
	}
	switch c := r.(type) {
	case interface{ Close(context.Context) error }:
		res.close = c.Close
	case interface{ Close() error }:
		res.close = func(context.Context) error { return c.Close() }
	case interface{ Close() }:
		res.close = func(context.Context) error { c.Close(); return nil }
	}
	if res.ping == nil && res.close == nil {
		panic(fmt.Sprintf("goapp: Register(%q): %T has no Ping(ctx) error or Close method; use RegisterFunc", name, r))
	}
	a.mu.Lock()
	a.resources = append(a.resources, res)
	a.mu.Unlock()
}

// RegisterFunc adds a resource from functions. Either may be nil.
func (a *App) RegisterFunc(name string, ping, close func(context.Context) error) {
	a.mu.Lock()
	a.resources = append(a.resources, resource{name: name, ping: ping, close: close})
	a.mu.Unlock()
}

// Background runs fn in its own goroutine once Run starts. Its ctx is
// cancelled at shutdown, after the HTTP server has stopped, and shutdown
// waits for fn to return. Use it for queue consumers and other workers.
//
// If fn returns an error (or panics) before shutdown begins, the app logs it
// and shuts down, and Run returns the error, so an orchestrator restarts the
// service instead of leaving it half working. Returning nil early is fine.
func (a *App) Background(name string, fn func(ctx context.Context) error) {
	a.mu.Lock()
	a.workers = append(a.workers, worker{name: name, fn: fn})
	a.mu.Unlock()
}

// OnStart adds a function that runs before the server starts listening,
// in registration order. An error stops startup: Run closes what was
// registered and returns it. Use it for migrations or warm-up.
func (a *App) OnStart(fn func(ctx context.Context) error) {
	a.mu.Lock()
	a.onStart = append(a.onStart, fn)
	a.mu.Unlock()
}

// OnShutdown adds a function that runs during shutdown after the workers
// have stopped and before resources are closed. Hooks run in reverse
// registration order, like defer.
func (a *App) OnShutdown(fn func(ctx context.Context) error) {
	a.mu.Lock()
	a.onStop = append(a.onStop, fn)
	a.mu.Unlock()
}

// Run starts the app and blocks until SIGINT or SIGTERM (see WithSignals),
// a background worker fails, or Shutdown is called; then it shuts down
// gracefully. It returns nil after a clean shutdown and an error when
// startup, a worker or any shutdown step failed or timed out, so main can
// exit non-zero.
func (a *App) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), a.set.signals...)
	defer stop()
	return a.RunContext(ctx)
}

// RunContext is Run without signal handling: it shuts down when ctx is done.
func (a *App) RunContext(ctx context.Context) error {
	if !a.started.CompareAndSwap(false, true) {
		return errors.New("goapp: Run called twice")
	}

	a.mu.Lock()
	onStart := append([]func(context.Context) error(nil), a.onStart...)
	workers := append([]worker(nil), a.workers...)
	a.mu.Unlock()

	for _, fn := range onStart {
		if err := fn(ctx); err != nil {
			err = fmt.Errorf("goapp: start: %w", err)
			a.log.Error("startup failed", zap.Error(err))
			return errors.Join(err, a.shutdown("startup failed"))
		}
	}

	ln := a.set.listener
	if ln == nil {
		var err error
		ln, err = net.Listen("tcp", a.cfg.Addr())
		if err != nil {
			err = fmt.Errorf("goapp: listen %s: %w", a.cfg.Addr(), err)
			a.log.Error("startup failed", zap.Error(err))
			return errors.Join(err, a.shutdown("startup failed"))
		}
	}

	a.listener = newDrainListener(ln)

	wctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	a.workerCancel = cancel
	for _, w := range workers {
		a.startWorker(wctx, w)
	}

	a.serveDone = make(chan error, 1)
	go func() {
		a.serveDone <- a.fiber.Listener(a.listener, fiber.ListenConfig{DisableStartupMessage: true})
	}()
	a.ready.Store(true)
	a.log.Info("listening", zap.String("addr", ln.Addr().String()), zap.String("app", a.cfg.Name))

	var runErr error
	reason := ""
	select {
	case <-ctx.Done():
		reason = "signal"
	case <-a.stopCh:
		reason = "Shutdown called"
	case err := <-a.workerErr:
		reason, runErr = "background worker failed", err
	case err := <-a.serveDone:
		a.serveDone <- err // let shutdown see the server already stopped
		reason, runErr = "server stopped", fmt.Errorf("goapp: serve: %w", err)
	}
	return errors.Join(runErr, a.shutdown(reason))
}

// Shutdown stops a running app gracefully, as a signal would, and waits for
// shutdown to finish or ctx to end. On an app that never ran it closes the
// registered resources. Calling it more than once returns the same result.
func (a *App) Shutdown(ctx context.Context) error {
	if !a.started.Load() {
		go a.shutdown("Shutdown called")
	} else {
		a.stopOnce.Do(func() { close(a.stopCh) })
	}
	select {
	case <-a.shutdownDone:
		return a.shutdownErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *App) startWorker(ctx context.Context, w worker) {
	a.workerWG.Add(1)
	go func() {
		defer a.workerWG.Done()
		err := func() (err error) {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("panic: %v", r)
					a.log.Error("background worker panicked", zap.String("worker", w.name),
						zap.Any("panic", r), zap.Stack("stack"))
				}
			}()
			return w.fn(ctx)
		}()
		if err == nil || ctx.Err() != nil {
			if err != nil && !errors.Is(err, context.Canceled) {
				a.log.Warn("background worker stopped with error", zap.String("worker", w.name), zap.Error(err))
			}
			return
		}
		err = fmt.Errorf("goapp: worker %s: %w", w.name, err)
		a.log.Error("background worker failed", zap.String("worker", w.name), zap.Error(err))
		select {
		case a.workerErr <- err:
		default:
		}
	}()
}

// shutdown runs the shutdown steps once; later callers get the same result.
func (a *App) shutdown(reason string) error {
	a.shutdownOnce.Do(func() {
		defer close(a.shutdownDone)
		a.shutdownErr = a.runShutdown(reason)
	})
	<-a.shutdownDone
	return a.shutdownErr
}

func (a *App) runShutdown(reason string) error {
	a.ready.Store(false)
	a.log.Info("shutting down", zap.String("reason", reason),
		zap.Duration("delay", a.cfg.ShutdownDelay), zap.Duration("timeout", a.cfg.ShutdownTimeout))

	if a.cfg.ShutdownDelay > 0 && a.serveDone != nil {
		time.Sleep(a.cfg.ShutdownDelay)
	}

	ctx, cancel := context.WithTimeout(context.Background(), a.cfg.ShutdownTimeout)
	defer cancel()
	var errs []error

	// 1. Stop accepting connections, end the ones waiting for a request and
	// finish in-flight requests.
	if a.serveDone != nil {
		a.listener.drain()
		if err := a.fiber.ShutdownWithContext(ctx); err != nil && !errors.Is(err, fiber.ErrNotRunning) {
			errs = append(errs, a.stepErr("http server", err))
		}
		served := make(chan struct{})
		go func() { <-a.serveDone; close(served) }()
		if err := waitOrDone(ctx, served); err != nil {
			errs = append(errs, a.stepErr("http server", err))
		}
	}

	// 2. Stop background workers and wait for them.
	if a.workerCancel != nil {
		a.workerCancel()
		done := make(chan struct{})
		go func() { a.workerWG.Wait(); close(done) }()
		if err := waitOrDone(ctx, done); err != nil {
			errs = append(errs, a.stepErr("background workers", err))
		}
	}

	a.mu.Lock()
	hooks := append([]func(context.Context) error(nil), a.onStop...)
	resources := append([]resource(nil), a.resources...)
	a.mu.Unlock()

	// 3. Shutdown hooks, last registered first.
	for i := len(hooks) - 1; i >= 0; i-- {
		if err := withDeadline(ctx, hooks[i]); err != nil {
			errs = append(errs, a.stepErr("shutdown hook "+strconv.Itoa(i), err))
		}
	}

	// 4. Close resources, last registered first.
	for i := len(resources) - 1; i >= 0; i-- {
		r := resources[i]
		if r.close == nil {
			continue
		}
		if err := withDeadline(ctx, r.close); err != nil {
			errs = append(errs, a.stepErr("close "+r.name, err))
		}
	}

	err := errors.Join(errs...)
	if err != nil {
		a.log.Error("shutdown finished with errors", zap.Error(err))
	} else {
		a.log.Info("shutdown complete")
	}
	_ = a.log.Sync() // stdout often refuses Sync; nothing to do about it
	return err
}

func (a *App) stepErr(step string, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		a.log.Error("shutdown step timed out", zap.String("step", step))
		return fmt.Errorf("goapp: %s: shutdown timeout exceeded", step)
	}
	a.log.Error("shutdown step failed", zap.String("step", step), zap.Error(err))
	return fmt.Errorf("goapp: %s: %w", step, err)
}

// waitOrDone waits for done, preferring it over an expired ctx so a step
// that finished just in time is not reported as timed out.
func waitOrDone(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	default:
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		select {
		case <-done:
			return nil
		default:
			return ctx.Err()
		}
	}
}

// withDeadline runs fn but returns when ctx ends even if fn ignores ctx.
func withDeadline(ctx context.Context, fn func(context.Context) error) error {
	done := make(chan error, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- fmt.Errorf("panic: %v", r)
			}
		}()
		done <- fn(ctx)
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *App) handleLive(c fiber.Ctx) error {
	return c.JSON(fiber.Map{"status": "ok"})
}

func (a *App) handleReady(c fiber.Ctx) error {
	if !a.ready.Load() {
		status := "starting"
		if a.started.Load() {
			status = "shutting down"
		}
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"status": status})
	}

	a.mu.Lock()
	resources := append([]resource(nil), a.resources...)
	a.mu.Unlock()

	ctx, cancel := context.WithTimeout(c.Context(), a.cfg.ReadyTimeout)
	defer cancel()

	type result struct {
		name string
		err  error
	}
	results := make(chan result, len(resources))
	n := 0
	for _, r := range resources {
		if r.ping == nil {
			continue
		}
		n++
		go func() { results <- result{r.name, withDeadline(ctx, r.ping)} }()
	}

	checks := make(map[string]string, n)
	healthy := true
	for range n {
		res := <-results
		if res.err != nil {
			healthy = false
			checks[res.name] = "fail"
			gologger.FromContext(c.Context(), a.log).Warn("readiness check failed",
				zap.String("resource", res.name), zap.Error(res.err))
			continue
		}
		checks[res.name] = "ok"
	}
	if !healthy {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"status": "fail", "checks": checks})
	}
	return c.JSON(fiber.Map{"status": "ok", "checks": checks})
}

// defaultSignals are the signals Run stops on.
var defaultSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}
