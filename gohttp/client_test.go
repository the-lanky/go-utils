package gohttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type message struct {
	Name string `json:"name"`
}

func TestJSONRetriesAndLogs(t *testing.T) {
	core, entries := observer.New(zap.InfoLevel)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/messages" || r.Header.Get("X-Request-ID") != "req-1" ||
			r.Header.Get("Authorization") != "Bearer header-secret" || r.Header.Get("Accept") != "application/json" ||
			r.URL.Query().Get("token") != "query-secret" || r.URL.Query().Get("credential") != "custom-secret" {
			t.Errorf("unexpected outbound request: %s %v", r.URL, r.Header)
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(message{Name: "received"})
	}))
	defer server.Close()
	headers := http.Header{"authorization": {"Bearer header-secret"}}
	client, err := New(Config{
		BaseURL: server.URL + "/api", Headers: headers, Retries: 1, MinBackoff: time.Millisecond,
	}, zap.New(core), WithLogOptions(gologger.RedactBodyKeys("credential")))
	if err != nil {
		t.Fatal(err)
	}
	headers["authorization"][0] = "changed"
	ctx := gologger.WithRequestID(context.Background(), "req-1")
	got, err := GetJSON[message](ctx, client, "messages?token=query-secret&credential=custom-secret&view=full")
	if got.Name != "received" || err != nil || calls.Load() != 2 {
		t.Fatalf("response = %+v, calls = %d, err = %v", got, calls.Load(), err)
	}
	logs := entries.All()
	if len(logs) != 2 {
		t.Fatalf("entries = %d", len(logs))
	}
	for _, entry := range logs {
		fields := entry.ContextMap()
		if entry.LoggerName != "GoHTTP" || fields["requestId"] != "req-1" {
			t.Fatalf("log = %+v", entry)
		}
		target, _ := fields["url"].(string)
		if !strings.Contains(target, "token=%5BREDACTED%5D") ||
			!strings.Contains(target, "credential=%5BREDACTED%5D") || !strings.Contains(target, "view=full") ||
			strings.Contains(fmt.Sprint(fields), "-secret") {
			t.Fatalf("outbound fields = %v", fields)
		}
	}
}

func TestPostJSONRetryPolicy(t *testing.T) {
	for _, retry := range []bool{false, true} {
		t.Run(fmt.Sprintf("retry=%t", retry), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var got message
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil || got.Name != "sent" ||
					r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("payload = %+v, headers = %v, err = %v", got, r.Header, err)
				}
				w.WriteHeader(http.StatusBadGateway)
				_, _ = io.WriteString(w, "upstream failed")
				calls.Add(1)
			}))
			defer server.Close()
			c, err := New(Config{
				Retries: 1, RetryNonIdempotent: retry, MinBackoff: time.Nanosecond,
			}, zap.NewNop())
			if err != nil {
				t.Fatal(err)
			}
			_, err = PostJSON[message, message](context.Background(), c, server.URL, message{Name: "sent"})
			var status *StatusError
			if !errors.As(err, &status) || status.Status != 502 || string(status.Body) != "upstream failed" {
				t.Fatalf("error = %v", err)
			}
			want := int32(1)
			if retry {
				want = 2
			}
			if got := calls.Load(); got != want {
				t.Fatalf("calls = %d, want %d", got, want)
			}
		})
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestRetryNetworkAndNonReplayableBody(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		t.Run(method, func(t *testing.T) {
			calls := 0
			raw := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Body != nil {
					r.Body.Close()
				}
				if calls == 1 {
					return nil, io.EOF
				}
				return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
			})}
			client, err := New(Config{Retries: 1, MinBackoff: time.Nanosecond}, zap.NewNop(), WithHTTPClient(raw))
			if err != nil {
				t.Fatal(err)
			}
			var body io.Reader
			if method == http.MethodPut {
				body = io.NopCloser(strings.NewReader("stream"))
			}
			req, err := http.NewRequest(method, "https://example.com/", body)
			if err != nil {
				t.Fatal(err)
			}
			res, err := client.Do(req)
			if method == http.MethodGet {
				if err != nil || calls != 2 {
					t.Fatalf("err = %v, calls = %d", err, calls)
				}
				res.Body.Close()
			} else if !errors.Is(err, io.EOF) || calls != 1 {
				t.Fatalf("err = %v, calls = %d", err, calls)
			}
		})
	}
}

func TestRetryAfter(t *testing.T) {
	calls := 0
	raw := &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Retry-After": {"60"}},
			Body:       http.NoBody,
		}, nil
	})}
	client, err := New(Config{Retries: 1, MinBackoff: time.Nanosecond}, zap.NewNop(), WithHTTPClient(raw))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err = GetJSON[message](ctx, client, "https://example.com/")
	if !errors.Is(err, context.DeadlineExceeded) || calls != 1 {
		t.Fatalf("err = %v, calls = %d", err, calls)
	}

	now := time.Now().UTC().Truncate(time.Second)
	if d := retryAfter(now.Add(3*time.Second).Format(http.TimeFormat), now); d != 3*time.Second {
		t.Fatalf("HTTP-date delay = %v", d)
	}
	if d := retryAfter("2", now); d != 2*time.Second {
		t.Fatalf("delta-seconds delay = %v", d)
	}
	if d := retryAfter("invalid", now); d != 0 {
		t.Fatalf("invalid header delay = %v", d)
	}
}

func TestStatusAndRedirectHandling(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/redirect":
			w.Header().Set("Location", "/large")
			w.WriteHeader(http.StatusFound)
		case "/large":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, strings.Repeat("x", maxStatusBodyBytes+1))
		case "/extra":
			_, _ = io.WriteString(w, "{} {}")
		case "/empty":
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	client, err := New(Config{BaseURL: server.URL, Retries: 2}, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for target, want := range map[string]int{"/redirect": 302, "/large": 400} {
		_, err := GetJSON[message](ctx, client, target)
		var status *StatusError
		if !errors.As(err, &status) || status.Status != want {
			t.Fatalf("GET %s: error = %v, want HTTP status %d", target, err, want)
		}
		if want == 400 && (!status.Truncated || len(status.Body) != maxStatusBodyBytes) {
			t.Fatalf("GET %s: truncated = %v, length = %d", target, status.Truncated, len(status.Body))
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}
	if _, err := GetJSON[message](ctx, client, "//other.example/"); err == nil {
		t.Fatal("cross-origin URL was accepted")
	}
	if _, err := GetJSON[message](ctx, client, "/extra"); err == nil {
		t.Fatal("multiple JSON values were accepted")
	}
	if got, err := GetJSON[message](ctx, client, "/empty"); err != nil || got != (message{}) {
		t.Fatalf("empty response = %+v, err = %v", got, err)
	}
}
