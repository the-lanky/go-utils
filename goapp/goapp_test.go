package goapp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// fakeRes records calls into a shared, ordered log.
type fakeRes struct {
	name    string
	pingErr error
	closeFn func()
	events  *events
}

func (f *fakeRes) Ping(context.Context) error { return f.pingErr }
func (f *fakeRes) Close() error {
	if f.closeFn != nil {
		f.closeFn()
	}
	f.events.add("close " + f.name)
	return nil
}

type events struct {
	mu   sync.Mutex
	list []string
}

func (e *events) add(s string) { e.mu.Lock(); e.list = append(e.list, s); e.mu.Unlock() }
func (e *events) all() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.list...)
}

// started runs app in the background and returns its base URL and Run's
// result channel.
func started(t *testing.T, cfg Config, setup func(*App), opts ...Option) (*App, string, chan error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	app := New(cfg, zap.NewNop(), append(opts, WithListener(ln))...)
	if setup != nil {
		setup(app)
	}
	done := make(chan error, 1)
	go func() { done <- app.RunContext(context.Background()) }()
	url := "http://" + ln.Addr().String()
	waitReady(t, url)
	return app, url, done
}

func waitReady(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if res, err := http.Get(url + "/healthz"); err == nil {
			res.Body.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("server did not start")
}

func getJSON(t *testing.T, url string) (int, map[string]any) {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(res.Body).Decode(&body)
	return res.StatusCode, body
}

func waitDone(t *testing.T, done chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
		return nil
	}
}

func TestHealthAndReadiness(t *testing.T) {
	ev := &events{}
	db := &fakeRes{name: "db", events: ev}
	app, url, done := started(t, Config{}, func(a *App) {
		a.Register("db", db)
		a.RegisterFunc("cache", func(context.Context) error { return nil }, nil)
	})

	if code, _ := getJSON(t, url+"/healthz"); code != 200 {
		t.Errorf("/healthz = %d", code)
	}
	code, body := getJSON(t, url+"/readyz")
	if code != 200 || body["checks"].(map[string]any)["db"] != "ok" {
		t.Errorf("/readyz = %d %v", code, body)
	}

	db.pingErr = errors.New("connection refused to 10.0.0.5")
	code, body = getJSON(t, url+"/readyz")
	checks := body["checks"].(map[string]any)
	if code != 503 || checks["db"] != "fail" || checks["cache"] != "ok" {
		t.Errorf("/readyz with failing db = %d %v", code, body)
	}
	if strings.Contains(toJSON(body), "10.0.0.5") {
		t.Error("/readyz leaks the error text")
	}

	if err := app.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := waitDone(t, done); err != nil {
		t.Fatalf("Run = %v", err)
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestReadyBeforeRun(t *testing.T) {
	app := New(Config{}, zap.NewNop())
	res, err := app.Fiber().Test(httptest.NewRequest("GET", "/readyz", nil))
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 503 {
		t.Errorf("/readyz before Run = %d, want 503", res.StatusCode)
	}
}

func TestGracefulShutdownOrder(t *testing.T) {
	ev := &events{}
	slowStarted := make(chan struct{})
	var readyDuringDelay int

	app, url, done := started(t, Config{ShutdownDelay: 300 * time.Millisecond}, func(a *App) {
		a.Register("postgres", &fakeRes{name: "postgres", events: ev})
		a.Register("redis", &fakeRes{name: "redis", events: ev})
		a.Background("consumer", func(ctx context.Context) error {
			<-ctx.Done()
			time.Sleep(50 * time.Millisecond) // finish the current message
			ev.add("worker stopped")
			return ctx.Err()
		})
		a.OnShutdown(func(context.Context) error { ev.add("hook 1"); return nil })
		a.OnShutdown(func(context.Context) error { ev.add("hook 2"); return nil })
		a.Fiber().Get("/slow", func(c fiber.Ctx) error {
			close(slowStarted)
			time.Sleep(600 * time.Millisecond)
			ev.add("slow request done")
			return c.SendString("finished")
		})
	})

	slowRes := make(chan string, 1)
	go func() {
		res, err := http.Get(url + "/slow")
		if err != nil {
			slowRes <- "error: " + err.Error()
			return
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		slowRes <- string(b)
	}()
	<-slowStarted

	go func() { _ = app.Shutdown(context.Background()) }()
	time.Sleep(100 * time.Millisecond) // inside ShutdownDelay: still serving
	readyDuringDelay, _ = getJSON(t, url+"/readyz")

	if err := waitDone(t, done); err != nil {
		t.Fatalf("Run = %v", err)
	}
	if got := <-slowRes; got != "finished" {
		t.Errorf("in-flight request: %q", got)
	}
	if readyDuringDelay != 503 {
		t.Errorf("/readyz during shutdown delay = %d, want 503", readyDuringDelay)
	}
	want := []string{"slow request done", "worker stopped", "hook 2", "hook 1", "close redis", "close postgres"}
	if got := ev.all(); !slices.Equal(got, want) {
		t.Errorf("order:\n got %v\nwant %v", got, want)
	}
}

func TestShutdownTimeout(t *testing.T) {
	ev := &events{}
	app, _, done := started(t, Config{ShutdownTimeout: 200 * time.Millisecond}, func(a *App) {
		a.Register("stuck", &fakeRes{name: "stuck", events: ev, closeFn: func() { time.Sleep(2 * time.Second) }})
	})
	start := time.Now()
	_ = app.Shutdown(context.Background())
	err := waitDone(t, done)
	if err == nil || !strings.Contains(err.Error(), "close stuck: shutdown timeout exceeded") {
		t.Errorf("Run = %v", err)
	}
	if time.Since(start) > time.Second {
		t.Errorf("shutdown took %v, timeout not enforced", time.Since(start))
	}
}

func TestWorkerFailureStopsApp(t *testing.T) {
	ev := &events{}
	_, _, done := started(t, Config{}, func(a *App) {
		a.Register("db", &fakeRes{name: "db", events: ev})
		a.Background("consumer", func(ctx context.Context) error {
			time.Sleep(50 * time.Millisecond)
			return errors.New("broker gone")
		})
	})
	err := waitDone(t, done)
	if err == nil || !strings.Contains(err.Error(), "worker consumer: broker gone") {
		t.Errorf("Run = %v", err)
	}
	if !slices.Contains(ev.all(), "close db") {
		t.Error("resources not closed after worker failure")
	}
}

func TestWorkerPanicStopsApp(t *testing.T) {
	_, _, done := started(t, Config{}, func(a *App) {
		a.Background("bad", func(ctx context.Context) error {
			time.Sleep(100 * time.Millisecond)
			panic("boom")
		})
	})
	if err := waitDone(t, done); err == nil || !strings.Contains(err.Error(), "panic: boom") {
		t.Errorf("Run = %v", err)
	}
}

func TestOnStartFailure(t *testing.T) {
	ev := &events{}
	app := New(Config{Port: 1}, zap.NewNop())
	app.Register("db", &fakeRes{name: "db", events: ev})
	app.OnStart(func(context.Context) error { return errors.New("migration failed") })
	err := app.RunContext(context.Background())
	if err == nil || !strings.Contains(err.Error(), "migration failed") {
		t.Errorf("Run = %v", err)
	}
	if !slices.Equal(ev.all(), []string{"close db"}) {
		t.Errorf("events = %v", ev.all())
	}
}

func TestSignalContext(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	app := New(Config{}, zap.NewNop(), WithListener(ln))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.RunContext(ctx) }()
	waitReady(t, "http://"+ln.Addr().String())
	cancel()
	if err := waitDone(t, done); err != nil {
		t.Errorf("Run = %v", err)
	}
}

func TestPanicRecovered(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	app := New(Config{}, zap.New(core))
	app.Fiber().Get("/boom", func(fiber.Ctx) error { panic("kaboom") })
	res, err := app.Fiber().Test(httptest.NewRequest("GET", "/boom", nil))
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 500 {
		t.Errorf("status = %d", res.StatusCode)
	}
	if logs.FilterMessage("panic in handler").Len() != 1 {
		t.Error("panic not logged")
	}
}

func TestDefaultMiddleware(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	app := New(Config{}, zap.New(core))
	app.Fiber().Get("/x", func(c fiber.Ctx) error { return c.SendString("x") })

	res, _ := app.Fiber().Test(httptest.NewRequest("GET", "/x", nil))
	if res.Header.Get("X-Request-ID") == "" {
		t.Error("no request ID")
	}
	if logs.FilterMessage("http request").Len() != 1 {
		t.Errorf("request not logged: %v", logs.All())
	}

	before := logs.Len()
	_, _ = app.Fiber().Test(httptest.NewRequest("GET", "/healthz", nil))
	if logs.Len() != before {
		t.Error("health probe was logged")
	}
}

func TestOptions(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	var custom bool
	app := New(Config{}, zap.New(core),
		WithoutDefaultMiddleware(),
		WithHealthPaths("/live", ""),
		WithMiddleware(func(c fiber.Ctx) error { custom = true; return c.Next() }),
		WithErrorHandler(func(c fiber.Ctx, err error) error { return c.Status(418).SendString("teapot") }),
		WithFiberConfig(fiber.Config{AppName: "custom"}),
	)
	app.Fiber().Get("/err", func(fiber.Ctx) error { return errors.New("x") })

	res, _ := app.Fiber().Test(httptest.NewRequest("GET", "/err", nil))
	if res.StatusCode != 418 {
		t.Errorf("custom error handler not used: %d", res.StatusCode)
	}
	if res.Header.Get("X-Request-ID") != "" || logs.FilterMessage("http request").Len() != 0 {
		t.Error("default middleware still on")
	}
	if !custom {
		t.Error("WithMiddleware not applied")
	}
	if res, _ := app.Fiber().Test(httptest.NewRequest("GET", "/live", nil)); res.StatusCode != 200 {
		t.Errorf("/live = %d", res.StatusCode)
	}
	// /readyz is off, so it is an unknown route, answered by the custom handler.
	if res, _ := app.Fiber().Test(httptest.NewRequest("GET", "/readyz", nil)); res.StatusCode != 418 {
		t.Errorf("/readyz should be off, got %d", res.StatusCode)
	}
	if app.Fiber().Config().AppName != "custom" {
		t.Error("fiber config not used")
	}
}

func TestRegisterShapes(t *testing.T) {
	app := New(Config{}, zap.NewNop())
	app.Register("ctx-close", closeCtx{})
	app.Register("no-err-close", closeNoErr{})
	defer func() {
		if recover() == nil {
			t.Error("Register with no Ping or Close should panic")
		}
	}()
	app.Register("nothing", struct{}{})
}

type closeCtx struct{}

func (closeCtx) Close(context.Context) error { return nil }

type closeNoErr struct{}

func (closeNoErr) Close() {}

func TestShutdownWithoutRun(t *testing.T) {
	ev := &events{}
	app := New(Config{}, zap.NewNop())
	app.Register("db", &fakeRes{name: "db", events: ev})
	if err := app.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ev.all(), []string{"close db"}) {
		t.Errorf("events = %v", ev.all())
	}
}

// A connection that never sends a request (a preconnect) must not hold up
// shutdown until the timeout.
func TestShutdownWithUnusedConnection(t *testing.T) {
	app, url, done := started(t, Config{ShutdownTimeout: 5 * time.Second}, nil)
	conn, err := net.Dial("tcp", strings.TrimPrefix(url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	time.Sleep(50 * time.Millisecond) // let the server accept it

	start := time.Now()
	_ = app.Shutdown(context.Background())
	if err := waitDone(t, done); err != nil {
		t.Fatalf("Run = %v", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("shutdown waited %v for an unused connection", d)
	}
}
