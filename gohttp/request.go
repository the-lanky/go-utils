package gohttp

import (
	"context"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
)

// Do sends req with default headers, request ID forwarding, and retries.
// Relative URLs resolve against BaseURL. Request headers override defaults.
// Retries with a body require req.GetBody. Close the final response body as
// usual. Use the JSON helpers to turn non-2xx responses into StatusError.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	req = req.Clone(ctx)
	u, err := c.requestURL(req.URL)
	if err != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}
	req.URL = u
	headers := c.headers.Clone()
	for name, values := range req.Header {
		headers[http.CanonicalHeaderKey(name)] = values
	}
	req.Header = headers
	if id := gologger.RequestID(ctx); c.forwardID && id != "" && req.Header.Get("X-Request-ID") == "" {
		req.Header.Set("X-Request-ID", id)
	}

	replayable := req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
	canRetry := replayable && (c.cfg.RetryNonIdempotent || idempotent(req.Method))
	backoff := c.cfg.MinBackoff
	log := gologger.FromContext(ctx, c.log)
	for attempt := 0; ; attempt++ {
		start := time.Now()
		res, err := c.http.Do(req)
		if entry := log.Check(zap.InfoLevel, "http outbound"); entry != nil {
			status := 0
			if res != nil {
				status = res.StatusCode
			}
			entry.Write(
				zap.String("method", req.Method),
				zap.String("url", gologger.RedactURL(req.URL, c.logOpts...)),
				zap.Int("status", status),
				zap.Int("attempt", attempt+1),
				zap.Duration("duration", time.Since(start)),
				zap.Bool("failed", err != nil),
			)
		}
		if !canRetry || attempt >= c.cfg.Retries || ctx.Err() != nil || !retryable(res, err) {
			return res, err
		}

		// Jitter between half of the current backoff and its full duration.
		delay := backoff - time.Duration(rand.Int64N(int64(backoff/2)+1))
		if res != nil {
			if res.StatusCode == http.StatusTooManyRequests {
				delay = max(delay, retryAfter(res.Header.Get("Retry-After"), time.Now()))
			}
			_, _ = io.CopyN(io.Discard, res.Body, 4096)
			res.Body.Close()
		}
		if err := wait(ctx, delay); err != nil {
			return nil, err
		}
		backoff += min(backoff, c.cfg.MaxBackoff-backoff)

		// RoundTrippers may still be closing the previous request body.
		req = req.Clone(ctx)
		if req.GetBody != nil {
			req.Body, err = req.GetBody()
			if err != nil {
				return nil, err
			}
		}
	}
}

func idempotent(method string) bool {
	switch method {
	case "", http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace, http.MethodPut, http.MethodDelete:
		return true
	default:
		return false
	}
}

func retryable(res *http.Response, err error) bool {
	if err == nil {
		return res.StatusCode == http.StatusTooManyRequests || (res.StatusCode >= 500 && res.StatusCode <= 599)
	}
	if res != nil || errors.Is(err, context.Canceled) {
		return false
	}
	var requestError *url.Error
	if errors.As(err, &requestError) {
		err = requestError.Err
	}
	var networkError net.Error
	return errors.As(err, &networkError) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func retryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.ParseUint(value, 10, 64); err == nil || errors.Is(err, strconv.ErrRange) {
		if seconds > math.MaxInt64/uint64(time.Second) {
			return time.Duration(math.MaxInt64)
		}
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(value); err == nil {
		return max(date.Sub(now), 0)
	}
	return 0
}

func wait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}
