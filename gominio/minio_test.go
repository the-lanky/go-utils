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
