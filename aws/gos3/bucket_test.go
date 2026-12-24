package gos3

import (
	"context"
	"testing"

	"go.uber.org/zap"
)

func TestBucketHandleName(t *testing.T) {
	ctx := context.Background()
	c, err := Open(ctx, GoS3Config{Region: "us-east-1", ProjectName: "myproject", AccessKeyID: "k", SecretAccessKey: "s"}, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for name, want := range map[string]string{"": "myproject", "images": "myproject-images", "-images": "myproject-images"} {
		if got := c.Bucket(name).Name(); got != want {
			t.Fatalf("Bucket(%q) = %q, want %q", name, got, want)
		}
	}
}
