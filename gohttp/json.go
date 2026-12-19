package gohttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

const maxStatusBodyBytes = 64 << 10

// StatusError describes a non-2xx response. Body holds up to 64 KiB.
type StatusError struct {
	Status    int
	Body      []byte
	Truncated bool
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("gohttp: unexpected HTTP status %d", e.Status)
}

// GetJSON sends a GET request and decodes its JSON response.
func GetJSON[T any](ctx context.Context, c *Client, target string) (T, error) {
	return doJSON[T](ctx, c, http.MethodGet, target, nil)
}

// PostJSON sends payload as JSON and decodes the JSON response.
func PostJSON[Req, Res any](ctx context.Context, c *Client, target string, payload Req) (Res, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		var zero Res
		return zero, fmt.Errorf("gohttp: encode request: %w", err)
	}
	return doJSON[Res](ctx, c, http.MethodPost, target, data)
}

func doJSON[T any](ctx context.Context, c *Client, method, target string, data []byte) (T, error) {
	var result T
	var body io.Reader
	if data != nil {
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return result, err
	}
	req.Header.Set("Accept", "application/json")
	if data != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.Do(req)
	if err != nil {
		return result, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		body, err := io.ReadAll(io.LimitReader(res.Body, maxStatusBodyBytes+1))
		statusErr := &StatusError{Status: res.StatusCode, Body: body}
		if len(body) > maxStatusBodyBytes {
			statusErr.Body = body[:maxStatusBodyBytes]
			statusErr.Truncated = true
		}
		if err != nil {
			return result, errors.Join(statusErr, err)
		}
		return result, statusErr
	}
	decoder := json.NewDecoder(res.Body)
	if err := decoder.Decode(&result); err != nil {
		if errors.Is(err, io.EOF) {
			return result, nil
		}
		return result, fmt.Errorf("gohttp: decode response: %w", err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("multiple JSON values")
		}
		return result, fmt.Errorf("gohttp: decode response: %w", err)
	}
	return result, nil
}
