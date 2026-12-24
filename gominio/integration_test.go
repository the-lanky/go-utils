package gominio

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/the-lanky/go-utils/v3/internal/storagetest"
	"go.uber.org/zap"
)

// Integration tests run against a real MinIO server:
//
//	docker run --rm -d -p 127.0.0.1:59000:9000 chainguard/minio server /data
//	GOMINIO_TEST_URL=http://minioadmin:minioadmin@127.0.0.1:59000 go test ./gominio/
//
// Each test creates its own bucket and removes it afterwards.
func testConfig(t *testing.T) GoMinioConfig {
	t.Helper()
	raw := os.Getenv("GOMINIO_TEST_URL")
	if raw == "" {
		t.Skip("GOMINIO_TEST_URL not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("GOMINIO_TEST_URL: %v", err)
	}
	secret, _ := u.User.Password()
	return GoMinioConfig{
		Endpoint:    u.Host,
		AccessKey:   u.User.Username(),
		SecretKey:   secret,
		ProjectName: fmt.Sprintf("gominio-test-%d", time.Now().UnixNano()),
		UseSSL:      u.Scheme == "https",
	}
}

// openTest opens a client whose ProjectName bucket exists.
func openTest(t *testing.T) (*Client, GoMinioConfig) {
	t.Helper()
	conf := testConfig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := Open(ctx, conf, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Client().MakeBucket(ctx, conf.ProjectName, minio.MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		for obj := range c.Client().ListObjects(ctx, conf.ProjectName, minio.ListObjectsOptions{Recursive: true}) {
			_ = c.Client().RemoveObject(ctx, conf.ProjectName, obj.Key, minio.RemoveObjectOptions{})
		}
		_ = c.Client().RemoveBucket(ctx, conf.ProjectName)
		_ = c.Close()
	})
	return c, conf
}

func TestIntegrationPing(t *testing.T) {
	c, _ := openTest(t)
	ctx := context.Background()
	if err := c.Ping(ctx); err != nil {
		t.Fatalf("Ping with an existing bucket: %v", err)
	}

	conf := testConfig(t)
	missing, err := Open(ctx, conf, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer missing.Close()
	if err := missing.Ping(ctx); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("Ping with a missing bucket: want a not found error, got %v", err)
	}
}

func TestIntegrationUploadAndRead(t *testing.T) {
	c, conf := openTest(t)
	ctx := context.Background()
	content := []byte("hello from gominio")

	res, err := c.UploadFile(ctx, "docs", "hello.txt", content, int64(len(content)), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if res.Key != "docs/hello.txt" {
		t.Fatalf("Key = %q, want docs/hello.txt", res.Key)
	}
	if want := "/" + conf.ProjectName + "/docs/hello.txt"; res.Location != want {
		t.Fatalf("Location = %q, want %q", res.Location, want)
	}
	info, err := c.Client().StatObject(ctx, conf.ProjectName, res.Key, minio.StatObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if info.ContentType != "text/plain" {
		t.Fatalf("ContentType = %q, want text/plain", info.ContentType)
	}

	obj, err := c.GetObject(ctx, "docs", "hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(obj)
	obj.Close()
	if err != nil || string(got) != string(content) {
		t.Fatalf("GetObject read %q, %v; want %q", got, err, content)
	}

	file, err := c.GetFile(ctx, "docs", "hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if !strings.HasSuffix(file.Name(), "hello.txt") {
		t.Fatalf("GetFile name %q should keep the key's base name", file.Name())
	}
	got, err = io.ReadAll(file)
	if err != nil || string(got) != string(content) {
		t.Fatalf("GetFile read %q, %v; want %q", got, err, content)
	}
}

func TestIntegrationMissingObject(t *testing.T) {
	c, _ := openTest(t)
	ctx := context.Background()

	if _, err := c.GetObject(ctx, "docs", "missing.txt"); err == nil {
		t.Fatal("GetObject: want an error for a missing object")
	} else if code := minio.ToErrorResponse(err).Code; code != "NoSuchKey" {
		t.Fatalf("GetObject error code = %q, want NoSuchKey (%v)", code, err)
	}
	if file, err := c.GetFile(ctx, "docs", "missing.txt"); err == nil {
		file.Close()
		os.Remove(file.Name())
		t.Fatal("GetFile: want an error for a missing object")
	}
}

func TestIntegrationUploadToMissingBucket(t *testing.T) {
	conf := testConfig(t)
	ctx := context.Background()
	c, err := Open(ctx, conf, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.UploadFile(ctx, "docs", "a.txt", []byte("a"), 1, "text/plain"); err == nil {
		t.Fatal("UploadFile: want an error when the bucket does not exist")
	}
}

func TestIntegrationBucketConformance(t *testing.T) {
	c, _ := openTest(t)
	storagetest.Run(t, c.Bucket(""))
}
