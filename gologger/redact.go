package gologger

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

const redacted = "[REDACTED]"

var (
	defaultRedactHeaders  = []string{"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie", "X-Api-Key"}
	defaultRedactBodyKeys = []string{"password", "token", "secret", "authorization", "apiKey"}
)

const (
	defaultMaxBodyBytes = 4096
	// maxRedactParseBytes caps the JSON bodies parsed for redaction. Larger
	// JSON bodies are logged as "[body omitted: N bytes]" rather than cut
	// unmasked, so no secret slips through.
	maxRedactParseBytes = 1 << 20
)

// HTTPOption adds redaction rules to the defaults used by HTTP loggers.
type HTTPOption func(*httpLogConfig)

type httpLogConfig struct {
	headers      map[string]bool // lower-case header names
	bodyKeys     []string        // lower-case substrings of JSON keys and query names
	maxBodyBytes int
}

// RedactHeaders masks more request headers, matched ignoring case.
// Always masked: Authorization, Proxy-Authorization, Cookie, Set-Cookie,
// X-Api-Key.
func RedactHeaders(names ...string) HTTPOption {
	return func(c *httpLogConfig) {
		for _, n := range names {
			c.headers[strings.ToLower(n)] = true
		}
	}
}

// RedactBodyKeys masks more JSON body keys and query parameters: any whose
// name contains one of keys, ignoring case, at any depth. Always masked:
// password, token, secret, authorization, apiKey.
func RedactBodyKeys(keys ...string) HTTPOption {
	return func(c *httpLogConfig) {
		for _, k := range keys {
			c.bodyKeys = append(c.bodyKeys, strings.ToLower(k))
		}
	}
}

// MaxBodyBytes sets how much of each body is logged. Default 4096; longer
// bodies are cut. Zero or less logs no body at all.
func MaxBodyBytes(n int) HTTPOption {
	return func(c *httpLogConfig) {
		c.maxBodyBytes = n
	}
}

func newHTTPLogConfig(opts []HTTPOption) *httpLogConfig {
	c := &httpLogConfig{
		headers:      make(map[string]bool, len(defaultRedactHeaders)),
		maxBodyBytes: defaultMaxBodyBytes,
	}
	RedactHeaders(defaultRedactHeaders...)(c)
	RedactBodyKeys(defaultRedactBodyKeys...)(c)
	for _, o := range opts {
		o(c)
	}
	return c
}

func (c *httpLogConfig) sensitiveKey(name string) bool {
	name = strings.ToLower(name)
	for _, k := range c.bodyKeys {
		if strings.Contains(name, k) {
			return true
		}
	}
	return false
}

func (c *httpLogConfig) redactHeaders(h map[string][]string) map[string][]string {
	out := make(map[string][]string, len(h))
	for k, v := range h {
		if c.headers[strings.ToLower(k)] {
			out[k] = []string{redacted}
		} else {
			out[k] = v
		}
	}
	return out
}

// redactQuery masks sensitive query parameters. It returns raw unchanged
// when nothing needs masking, so the original order is kept.
func (c *httpLogConfig) redactQuery(raw string) string {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return redacted
	}
	changed := false
	for k, vs := range values {
		if c.sensitiveKey(k) {
			for i := range vs {
				vs[i] = redacted
			}
			changed = true
		}
	}
	if !changed {
		return raw
	}
	return values.Encode()
}

// RedactURL returns a URL for logging with sensitive query values masked.
// User info and fragments are omitted.
func RedactURL(u *url.URL, opts ...HTTPOption) string {
	safe := *u
	safe.User = nil
	safe.Fragment = ""
	safe.RawFragment = ""
	safe.RawQuery = newHTTPLogConfig(opts).redactQuery(u.RawQuery)
	return safe.String()
}

// body returns the body to log: sensitive JSON keys masked, then cut to
// maxBodyBytes. Nil when there is nothing to log.
func (c *httpLogConfig) body(b []byte) *string {
	if len(b) == 0 || c.maxBodyBytes <= 0 {
		return nil
	}
	if trimmed := bytes.TrimSpace(b); len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		if len(b) > maxRedactParseBytes {
			s := fmt.Sprintf("[body omitted: %d bytes]", len(b))
			return &s
		}
		if masked, ok := c.redactJSON(b); ok {
			b = masked
		}
	}
	s := truncate(b, c.maxBodyBytes)
	return &s
}

func (c *httpLogConfig) redactJSON(b []byte) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	if !c.walk(v) {
		return b, true // nothing masked: keep the original bytes
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, false
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), true
}

// walk masks sensitive keys in place and reports whether it masked any.
func (c *httpLogConfig) walk(v any) bool {
	masked := false
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if c.sensitiveKey(k) {
				t[k] = redacted
				masked = true
			} else if c.walk(val) {
				masked = true
			}
		}
	case []any:
		for _, val := range t {
			if c.walk(val) {
				masked = true
			}
		}
	}
	return masked
}

func truncate(b []byte, max int) string {
	if len(b) <= max {
		return string(b)
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(b[cut]) {
		cut--
	}
	return fmt.Sprintf("%s…(truncated, %d bytes)", b[:cut], len(b))
}
