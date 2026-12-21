package gologger

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func resetFallback(t *testing.T) {
	t.Helper()
	SetFallback()
	t.Cleanup(func() { SetFallback() })
}

func TestFallbackDefaultsWriteFile(t *testing.T) {
	t.Chdir(t.TempDir())
	captureStdout(t)
	resetFallback(t)

	log := Fallback("GoRedis")
	log.Info("hello")
	_ = log.Sync()

	data, err := os.ReadFile(filepath.Join(defaultLogDir, "app-"+time.Now().Format(dateLayout)+".log"))
	if err != nil {
		t.Fatalf("fallback must write the log file by default: %v", err)
	}
	rec := decodeLines(t, string(data))[0]
	if rec["serviceName"] != "GoRedis" {
		t.Fatalf("serviceName = %v, want GoRedis", rec["serviceName"])
	}
}

func TestFallbackFileOffCreatesNoDir(t *testing.T) {
	t.Chdir(t.TempDir())
	out := captureStdout(t)
	resetFallback(t)
	SetFallback(SetFileOutput(false))

	log := Fallback("GoRedis")
	log.Info("hello")
	_ = log.Sync()

	if _, err := os.Stat(defaultLogDir); !os.IsNotExist(err) {
		t.Fatalf("%s exists, want no log dir (err=%v)", defaultLogDir, err)
	}
	if !strings.Contains(out.String(), "hello") {
		t.Fatalf("stdout = %q, want the message", out.String())
	}
}

func TestFallbackOptionOrder(t *testing.T) {
	t.Chdir(t.TempDir())
	resetFallback(t)

	tests := []struct {
		name        string
		setFallback []Option
		pkgOpts     []Option
		wantService string
		wantProd    bool
	}{
		{"component name", nil, nil, "GoMail", false},
		{"package opts apply", nil, []Option{SetIsProduction(true)}, "GoMail", true},
		{"SetFallback wins over package", []Option{SetIsProduction(false)}, []Option{SetIsProduction(true)}, "GoMail", false},
		{"SetFallback service name", []Option{SetServiceName("orders-api"), SetIsProduction(true)}, nil, "orders-api", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := captureStdout(t)
			SetFallback(append([]Option{SetFileOutput(false)}, tt.setFallback...)...)

			log := Fallback("GoMail", tt.pkgOpts...)
			log.Warn("hello")
			_ = log.Sync()

			if !tt.wantProd {
				if strings.HasPrefix(strings.TrimSpace(out.String()), "{") {
					t.Fatalf("stdout = %q, want console text", out.String())
				}
				return
			}
			rec := decodeLines(t, out.String())[0]
			if rec["serviceName"] != tt.wantService {
				t.Fatalf("serviceName = %v, want %s", rec["serviceName"], tt.wantService)
			}
			if rec["isProduction"] != true {
				t.Fatalf("isProduction = %v, want true", rec["isProduction"])
			}
		})
	}
}

func TestSetFallbackCopiesOptions(t *testing.T) {
	t.Chdir(t.TempDir())
	captureStdout(t)
	resetFallback(t)

	opts := []Option{SetFileOutput(false)}
	SetFallback(opts...)
	opts[0] = SetFileOutput(true)

	Fallback("GoS3").Info("hello")
	if _, err := os.Stat(defaultLogDir); !os.IsNotExist(err) {
		t.Fatal("changing the caller's slice must not change the fallback options")
	}
}

func TestFallbackKeepsGlobal(t *testing.T) {
	t.Chdir(t.TempDir())
	captureStdout(t)
	keepGlobal(t)
	resetFallback(t)

	global := New(SetFileOutput(false))
	if Fallback("GoHTTP", SetFileOutput(false)) == global || Logger != global {
		t.Fatal("Fallback must not replace the global Logger")
	}
}

func TestFallbackConcurrent(t *testing.T) {
	t.Chdir(t.TempDir())
	captureStdout(t)
	resetFallback(t)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); SetFallback(SetFileOutput(false)) }()
		go func() { defer wg.Done(); _ = Fallback("GoRabbit", SetFileOutput(false)) }()
	}
	wg.Wait()
}
