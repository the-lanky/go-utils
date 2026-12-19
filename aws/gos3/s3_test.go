package gos3

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"go.uber.org/zap"
)

func TestBucketName(t *testing.T) {
	cases := []struct{ project, bucket, want string }{
		{"myproject", "", "myproject"},
		{"myproject", "images", "myproject-images"},
		{"myproject", "-images", "myproject-images"},
		{"myproject", ".images", "myproject-images"},
		{"", "images", "images"},
		{" myproject ", " images ", "myproject-images"},
	}
	for _, c := range cases {
		if got := bucketName(c.project, c.bucket); got != c.want {
			t.Errorf("bucketName(%q, %q) = %q, want %q", c.project, c.bucket, got, c.want)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

func TestClientPingGetAndPresign(t *testing.T) {
	ctx := context.Background()
	var requests []string
	cfg := GoS3Config{
		Region: "us-east-1", BaseEndpoint: "https://s3.example", ProjectName: "project",
		AccessKeyID: "test-access", SecretAccessKey: "test-secret",
	}
	c, err := Open(ctx, cfg, zap.NewNop(), WithHealthBucket("project-images"),
		WithS3Options(func(o *s3.Options) {
			o.HTTPClient = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests = append(requests, r.Method+" "+r.URL.Path)
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header),
					Body: io.NopCloser(strings.NewReader("data"))}, nil
			})
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	body, err := c.GetFile(ctx, "images", "album/a.png")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil || string(data) != "data" {
		t.Fatalf("body = %q, err = %v", data, err)
	}
	if want := []string{"HEAD /project-images", "GET /project-images/album/a.png"}; !slices.Equal(requests, want) {
		t.Fatalf("requests = %v, want %v", requests, want)
	}
	target, err := c.PresignGet(ctx, "images", "album/a.png", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(target)
	if err != nil || u.Host != "s3.example" || u.Path != "/project-images/album/a.png" ||
		u.Query().Get("X-Amz-Expires") != "60" || u.Query().Get("X-Amz-Signature") == "" {
		t.Fatalf("unexpected presign URL %q, err = %v", target, err)
	}
	if _, err := c.PresignGet(ctx, "images", "a.png", 0); err == nil {
		t.Fatal("PresignGet accepted a zero expiry")
	}
	if c.Client() == nil {
		t.Fatal("missing SDK client")
	}
}
