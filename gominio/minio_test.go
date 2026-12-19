package gominio

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"
	"go.uber.org/zap"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPingChecksConfiguredBucket(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNotFound} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			calls := 0
			cfg := GoMinioConfig{Endpoint: "minio.example", ProjectName: "avatars", AccessKey: "user", SecretKey: "password"}
			client, err := Open(context.Background(), cfg, zap.NewNop(), WithMinioOptions(func(o *minio.Options) {
				o.Region = "us-east-1"
				o.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					if r.Method != http.MethodHead || strings.TrimSuffix(r.URL.Path, "/") != "/avatars" {
						t.Errorf("request = %s %s", r.Method, r.URL)
					}
					return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
				})
			}))
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			err = client.Ping(context.Background())
			if (err != nil) != (status == http.StatusNotFound) || calls != 1 || client.Client() == nil {
				t.Fatalf("Ping returned %v after %d requests", err, calls)
			}
		})
	}
}

func TestOpenReturnsContextAndEndpointErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Open(ctx, GoMinioConfig{}, zap.NewNop()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Open returned %v", err)
	}
	if _, err := Open(context.Background(), GoMinioConfig{Endpoint: "https://minio.example/path"}, zap.NewNop()); err == nil {
		t.Fatal("Open accepted an invalid endpoint")
	}
}

func TestGetObjectStreams(t *testing.T) {
	const body = "hello avatar"
	client := newObjectTestClient(t, func(r *http.Request) *http.Response {
		if r.URL.Path != "/myproject/avatars/a.png" {
			t.Errorf("request = %s %s", r.Method, r.URL)
		}
		h := make(http.Header)
		h.Set("Content-Length", "12")
		h.Set("Content-Type", "image/png")
		h.Set("ETag", `"abc"`)
		h.Set("Last-Modified", "Sat, 19 Dec 2026 10:00:00 GMT")
		return &http.Response{StatusCode: http.StatusOK, Header: h, ContentLength: int64(len(body)),
			Body: io.NopCloser(strings.NewReader(body))}
	})
	rc, err := client.GetObject(context.Background(), "avatars", "a.png")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil || string(got) != body {
		t.Fatalf("read %q, %v", got, err)
	}
}

func TestGetObjectMissing(t *testing.T) {
	client := newObjectTestClient(t, func(r *http.Request) *http.Response {
		h := make(http.Header)
		h.Set("Content-Type", "application/xml")
		const xml = `<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>missing</Message></Error>`
		return &http.Response{StatusCode: http.StatusNotFound, Header: h, Body: io.NopCloser(strings.NewReader(xml))}
	})
	rc, err := client.GetObject(context.Background(), "avatars", "nope.png")
	if err == nil {
		rc.Close()
		t.Fatal("GetObject returned no error for a missing object")
	}
	if minio.ToErrorResponse(err).Code != "NoSuchKey" {
		t.Fatalf("error = %v", err)
	}
}

func newObjectTestClient(t *testing.T, respond func(*http.Request) *http.Response) *Client {
	t.Helper()
	cfg := GoMinioConfig{Endpoint: "minio.example", ProjectName: "myproject", AccessKey: "user", SecretKey: "password"}
	client, err := Open(context.Background(), cfg, zap.NewNop(), WithMinioOptions(func(o *minio.Options) {
		o.Region = "us-east-1"
		o.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			res := respond(r)
			res.Request = r
			return res, nil
		})
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}
