package gominio

import (
	"context"
	"testing"

	"go.uber.org/zap"
)

func TestBucketName(t *testing.T) {
	c, err := Open(context.Background(), GoMinioConfig{Endpoint: "localhost:9000", ProjectName: "myproject"}, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got := c.Bucket("").Name(); got != "myproject" {
		t.Fatalf(`Bucket("") = %q, want the ProjectName bucket`, got)
	}
	if got := c.Bucket("archive").Name(); got != "archive" {
		t.Fatalf(`Bucket("archive") = %q, want archive`, got)
	}
}
