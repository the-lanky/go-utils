package gologger

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// logRequest runs one request through a handler that calls CreateLogger and
// returns the logged "http" record as JSON-decoded map.
func logRequest(t *testing.T, req func() *fiberTestReq, opts ...HTTPOption) map[string]any {
	t.Helper()
	core, logs := observer.New(zapcore.DebugLevel)
	log := zap.New(core)

	r := req()
	app := fiber.New()
	app.Post("/login", func(c fiber.Ctx) error {
		c.SetContext(WithFields(c.Context(), zap.String("requestId", "r1")))
		if err := c.SendString(r.response); err != nil {
			return err
		}
		CreateLogger(c, "response", log, nil, nil, nil, opts...)
		return nil
	})
	httpReq := httptest.NewRequest("POST", "/login?user=a&access_token=t0k", strings.NewReader(r.body))
	for k, v := range r.headers {
		httpReq.Header.Set(k, v)
	}
	if _, err := app.Test(httpReq); err != nil {
		t.Fatal(err)
	}
	if logs.Len() != 1 {
		t.Fatalf("want 1 entry, got %d", logs.Len())
	}
	e := logs.All()[0]
	if e.Message != "http response" || e.ContextMap()["requestId"] != "r1" {
		t.Fatalf("entry %q fields %v", e.Message, e.ContextMap())
	}
	raw, err := json.Marshal(e.ContextMap()["http"])
	if err != nil {
		t.Fatal(err)
	}
	var rec map[string]any
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

type fiberTestReq struct {
	headers  map[string]string
	body     string
	response string
}

func TestCreateLoggerRedacts(t *testing.T) {
	rec := logRequest(t, func() *fiberTestReq {
		return &fiberTestReq{
			headers: map[string]string{
				"Authorization": "Bearer secret",
				"Cookie":        "sid=abc",
				"X-Internal":    "keep-me",
				"Content-Type":  "application/json",
			},
			body:     `{"user":"a","password":"hunter2","profile":{"refreshToken":"rt","name":"A"},"items":[{"apiKey":"k"}]}`,
			response: `{"accessToken":"at","ok":true}`,
		}
	}, RedactHeaders("X-Internal"))

	headers := rec["headers"].(map[string]any)
	for _, h := range []string{"Authorization", "Cookie", "X-Internal"} {
		if got := headers[h].([]any)[0]; got != redacted {
			t.Errorf("header %s = %v", h, got)
		}
	}

	body := rec["requestBody"].(string)
	for _, secret := range []string{"hunter2", `"rt"`, `"k"`} {
		if strings.Contains(body, secret) {
			t.Errorf("request body leaks %s: %s", secret, body)
		}
	}
	if !strings.Contains(body, `"name":"A"`) {
		t.Errorf("request body lost a normal field: %s", body)
	}
	if res := rec["responseBody"].(string); strings.Contains(res, `"at"`) || !strings.Contains(res, `"ok":true`) {
		t.Errorf("response body = %s", res)
	}
	if q := rec["query"].(string); strings.Contains(q, "t0k") || !strings.Contains(q, "user=a") {
		t.Errorf("query = %s", q)
	}
	if fp := rec["fullPath"].(string); strings.Contains(fp, "t0k") {
		t.Errorf("fullPath = %s", fp)
	}
}

func TestCreateLoggerTruncatesBody(t *testing.T) {
	rec := logRequest(t, func() *fiberTestReq {
		return &fiberTestReq{body: strings.Repeat("é", 100), response: "ok"}
	}, MaxBodyBytes(11))

	body := rec["requestBody"].(string)
	if !strings.HasPrefix(body, "ééééé…(truncated, 200 bytes)") {
		t.Fatalf("body = %q", body)
	}
}
