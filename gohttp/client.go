// Package gohttp provides a context-aware outbound HTTP client and JSON helpers.
package gohttp

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
)

// Config controls the HTTP client and its retry policy.
type Config struct {
	BaseURL            string        `mapstructure:"baseURL"`
	Timeout            time.Duration `mapstructure:"timeout"`
	Headers            http.Header   `mapstructure:"headers"`
	Retries            int           `mapstructure:"retries"`
	RetryNonIdempotent bool          `mapstructure:"retryNonIdempotent"`
	MinBackoff         time.Duration `mapstructure:"minBackoff"`
	MaxBackoff         time.Duration `mapstructure:"maxBackoff"`
}

// Client wraps an http.Client and is safe to reuse across requests.
type Client struct {
	http      *http.Client
	base      *url.URL
	headers   http.Header
	cfg       Config
	log       *zap.Logger
	logOpts   []gologger.HTTPOption
	forwardID bool
}

// Option customizes New.
type Option func(*Client)

// WithHTTPClient copies the supplied client's configuration. Its transport,
// cookie jar and redirect policy are reused. A nonzero Config.Timeout overrides
// the supplied client's timeout.
func WithHTTPClient(client *http.Client) Option {
	return func(c *Client) {
		if client != nil {
			copy := *client
			c.http = &copy
		}
	}
}

// WithLogOptions adds URL query redaction rules to the outbound logger.
func WithLogOptions(opts ...gologger.HTTPOption) Option {
	opts = slices.Clone(opts)
	return func(c *Client) { c.logOpts = append(c.logOpts, opts...) }
}

// WithRequestIDForwarding controls whether Do copies the context's request ID.
func WithRequestIDForwarding(enabled bool) Option {
	return func(c *Client) { c.forwardID = enabled }
}

// New constructs a client. By default it uses a 10s per-attempt timeout,
// returns redirects as responses, and performs no additional retries.
// A negative Timeout disables the client timeout. Use a request context to
// set a deadline across attempts and retry waits.
func New(cfg Config, log *zap.Logger, opts ...Option) (*Client, error) {
	if cfg.Retries < 0 || cfg.MinBackoff < 0 || cfg.MaxBackoff < 0 {
		return nil, fmt.Errorf("gohttp: retries and backoff must be nonnegative")
	}
	if cfg.MinBackoff == 0 {
		cfg.MinBackoff = 100 * time.Millisecond
	}
	if cfg.MaxBackoff == 0 {
		cfg.MaxBackoff = 2 * time.Second
	}
	if cfg.MinBackoff > cfg.MaxBackoff {
		return nil, fmt.Errorf("gohttp: MinBackoff must not exceed MaxBackoff")
	}
	base, err := parseBaseURL(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	headers := make(http.Header, len(cfg.Headers))
	for name, values := range cfg.Headers {
		headers[http.CanonicalHeaderKey(name)] = slices.Clone(values)
	}
	cfg.Headers = nil

	if log == nil {
		log = gologger.NewLogger(gologger.SetServiceName("GoHTTP"), gologger.SetFileOutput(false))
	}
	c := &Client{
		http: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		base:      base,
		headers:   headers,
		cfg:       cfg,
		log:       log.Named("GoHTTP"),
		forwardID: true,
	}
	for _, opt := range opts {
		opt(c)
	}
	if cfg.Timeout != 0 {
		c.http.Timeout = max(cfg.Timeout, 0)
	}
	return c, nil
}

// HTTP returns the underlying client. Like http.Client, configure it before
// sharing it with concurrent callers.
func (c *Client) HTTP() *http.Client { return c.http }

func parseBaseURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || !isHTTPURL(u) || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, fmt.Errorf("gohttp: BaseURL must be an absolute HTTP(S) URL without credentials, query or fragment")
	}
	if !strings.HasSuffix(u.Path, "/") || !strings.HasSuffix(u.EscapedPath(), "/") {
		u.Path += "/"
		if u.RawPath != "" {
			u.RawPath += "/"
		}
	}
	return u, nil
}

func isHTTPURL(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.Opaque == "" && u.User == nil
}

func (c *Client) requestURL(u *url.URL) (*url.URL, error) {
	if u == nil {
		return nil, fmt.Errorf("gohttp: request URL is required")
	}
	if c.base != nil {
		u = c.base.ResolveReference(u)
		if u.Scheme != c.base.Scheme || !strings.EqualFold(u.Host, c.base.Host) {
			return nil, fmt.Errorf("gohttp: request URL is outside BaseURL's origin")
		}
	}
	if !isHTTPURL(u) {
		return nil, fmt.Errorf("gohttp: request requires an absolute HTTP(S) URL or a BaseURL")
	}
	return u, nil
}
