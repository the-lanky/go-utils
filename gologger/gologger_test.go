package gologger

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// captureStdout sends console output to a buffer for the rest of the test.
func captureStdout(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prev := stdout
	stdout = func() zapcore.WriteSyncer { return zapcore.AddSync(buf) }
	t.Cleanup(func() { stdout = prev })
	return buf
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func keepGlobal(t *testing.T) {
	prev := Logger
	t.Cleanup(func() { Logger = prev })
}

func decodeLines(t *testing.T, data string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(data), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("not JSON: %v\n%s", err, line)
		}
		out = append(out, rec)
	}
	return out
}

func TestNewLoggerKeepsGlobal(t *testing.T) {
	t.Chdir(t.TempDir())
	captureStdout(t)
	keepGlobal(t)

	global := New(SetServiceName("app"))
	if Logger != global {
		t.Fatal("New must set the global Logger")
	}

	other := NewLogger(SetServiceName("GoRedis"))
	if other == global || Logger != global {
		t.Fatal("NewLogger must not replace the global Logger")
	}
}

func TestSharedLogFile(t *testing.T) {
	dir := t.TempDir()
	a := sharedLogFile(dir)
	b := sharedLogFile(dir + "/.")
	c := sharedLogFile(t.TempDir())
	if a != b {
		t.Fatal("same directory must share one writer")
	}
	if a == c {
		t.Fatal("different directories must not share a writer")
	}
}

func TestNewLoggerWritesJSONFile(t *testing.T) {
	dir := t.TempDir()
	captureStdout(t)

	log := NewLogger(
		SetServiceName("orders"),
		SetIsProduction(true),
		SetLogDir(dir),
		SetFields(map[string]any{"region": "ap-southeast-1"}),
	)
	log.Debug("hidden in production")
	log.Named("checkout").Info("hello", zap.String("user", "u1"))

	data, err := os.ReadFile(filepath.Join(dir, "app-"+time.Now().Format(dateLayout)+".log"))
	if err != nil {
		t.Fatal(err)
	}
	recs := decodeLines(t, string(data))
	if len(recs) != 1 {
		t.Fatalf("want 1 line (Debug filtered in production), got %d:\n%s", len(recs), data)
	}
	want := map[string]any{
		"@level":       "info",
		"@message":     "hello",
		"component":    "checkout",
		"serviceName":  "orders",
		"isProduction": true,
		"region":       "ap-southeast-1",
		"user":         "u1",
	}
	for k, v := range want {
		if recs[0][k] != v {
			t.Errorf("%s = %v, want %v", k, recs[0][k], v)
		}
	}
	if _, err := time.Parse(timeLayout, recs[0]["@time"].(string)); err != nil {
		t.Errorf("@time %v: %v", recs[0]["@time"], err)
	}
}

func TestProductionStdoutIsJSON(t *testing.T) {
	out := captureStdout(t)

	log := NewLogger(SetIsProduction(true), SetFileOutput(false), SetServiceName("api"))
	log.Info("ready", zap.Int("port", 8080))

	recs := decodeLines(t, out.String())
	if len(recs) != 1 || recs[0]["@message"] != "ready" || recs[0]["serviceName"] != "api" || recs[0]["port"] != float64(8080) {
		t.Fatalf("stdout = %s", out.String())
	}
}

func TestDevelopmentStdoutIsText(t *testing.T) {
	out := captureStdout(t)

	NewLogger(SetFileOutput(false)).Named("orders").Debug("visible in development")

	s := out.String()
	if strings.HasPrefix(s, "{") || !strings.Contains(s, "visible in development") || !strings.Contains(s, "orders") {
		t.Fatalf("stdout = %q", s)
	}
}

func TestFileOutputOffCreatesNoDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	captureStdout(t)

	NewLogger(SetFileOutput(false)).Info("stdout only")

	if _, err := os.Stat(defaultLogDir); !os.IsNotExist(err) {
		t.Fatalf("%s must not exist, stat err = %v", defaultLogDir, err)
	}
}

func TestNamedWithoutGlobalIsNoop(t *testing.T) {
	keepGlobal(t)
	Logger = nil
	Named("x").Info("must not panic")
}
