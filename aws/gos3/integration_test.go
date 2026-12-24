package gos3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	"github.com/the-lanky/go-utils/v3/internal/storagetest"
	"go.uber.org/zap"
)

// Integration tests run against any S3-compatible server, such as MinIO:
//
//	docker run --rm -d -p 127.0.0.1:59000:9000 chainguard/minio server /data
//	GOS3_TEST_URL=http://minioadmin:minioadmin@127.0.0.1:59000 go test ./aws/gos3/
//
// Each test creates its own buckets and removes them afterwards.
func testConfig(t *testing.T) GoS3Config {
	t.Helper()
	raw := os.Getenv("GOS3_TEST_URL")
	if raw == "" {
		t.Skip("GOS3_TEST_URL not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("GOS3_TEST_URL: %v", err)
	}
	secret, _ := u.User.Password()
	return GoS3Config{
		Region:          "us-east-1",
		BaseEndpoint:    u.Scheme + "://" + u.Host,
		AccessKeyID:     u.User.Username(),
		SecretAccessKey: secret,
		ProjectName:     fmt.Sprintf("gos3-test-%d", time.Now().UnixNano()),
	}
}

// openTest opens a client and creates the ProjectName bucket (used by Ping)
// and the "<ProjectName>-files" bucket (used for objects).
func openTest(t *testing.T) *Client {
	t.Helper()
	conf := testConfig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Open(ctx, conf, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	buckets := []string{bucketName(conf.ProjectName, ""), bucketName(conf.ProjectName, "files")}
	for _, b := range buckets {
		if _, err := c.Client().CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(b)}); err != nil {
			t.Fatalf("create bucket %s: %v", b, err)
		}
	}
	t.Cleanup(func() {
		ctx := context.Background()
		for _, b := range buckets {
			list, err := c.Client().ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(b)})
			if err == nil {
				for _, obj := range list.Contents {
					_, _ = c.Client().DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(b), Key: obj.Key})
				}
			}
			_, _ = c.Client().DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(b)})
		}
		_ = c.Close()
	})
	return c
}

func TestIntegrationPing(t *testing.T) {
	c := openTest(t)
	ctx := context.Background()
	if err := c.Ping(ctx); err != nil {
		t.Fatalf("Ping with an existing bucket: %v", err)
	}

	missing, err := Open(ctx, testConfig(t), zap.NewNop(), WithHealthBucket("gos3-test-missing"))
	if err != nil {
		t.Fatal(err)
	}
	defer missing.Close()
	if err := missing.Ping(ctx); err == nil {
		t.Fatal("Ping with a missing bucket: want an error")
	}
}

func TestIntegrationUploadGetAndPresign(t *testing.T) {
	c := openTest(t)
	ctx := context.Background()
	content := []byte("hello from gos3")

	path := filepath.Join(t.TempDir(), "hello.txt")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	res, err := c.UploadFile(ctx, "files", "docs/hello.txt", file)
	if err != nil {
		t.Fatal(err)
	}
	if res.Location == "" {
		t.Fatal("UploadFile: want a Location")
	}

	body, err := c.GetFile(ctx, "files", "docs/hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(body)
	body.Close()
	if err != nil || string(got) != string(content) {
		t.Fatalf("GetFile read %q, %v; want %q", got, err, content)
	}

	link, err := c.PresignGet(ctx, "files", "docs/hello.txt", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	got, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || err != nil || string(got) != string(content) {
		t.Fatalf("presigned GET: status %d, body %q, %v; want 200 and %q", resp.StatusCode, got, err, content)
	}
}

func TestIntegrationMissingObject(t *testing.T) {
	c := openTest(t)
	_, err := c.GetFile(context.Background(), "files", "missing.txt")
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) || apiErr.ErrorCode() != "NoSuchKey" {
		t.Fatalf("GetFile: want a NoSuchKey error, got %v", err)
	}
}

func TestIntegrationBucketConformance(t *testing.T) {
	c := openTest(t)
	storagetest.Run(t, c.Bucket("files"))
}
