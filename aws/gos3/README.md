# gos3

Upload or download S3 objects and generate presigned download URLs.

`github.com/the-lanky/go-utils/v3/aws/gos3`

```go
package example

import (
	"context"
	"io"
	"time"

	"github.com/the-lanky/go-utils/v3/aws/gos3"
	"github.com/the-lanky/go-utils/v3/goapp"
)

func registerS3(ctx context.Context, app *goapp.App, conf gos3.GoS3Config) (*gos3.Client, error) {
	client, err := gos3.Open(ctx, conf, app.Logger(), gos3.WithHealthBucket("myproject-images"))
	if err != nil {
		return nil, err
	}
	app.Register("s3", client)
	return client, nil
}

func openImage(ctx context.Context, client *gos3.Client, key string) (io.ReadCloser, error) {
	return client.GetFile(ctx, "images", key)
}

func imageURL(ctx context.Context, client *gos3.Client, key string) (string, error) {
	return client.PresignGet(ctx, "images", key, 15*time.Minute)
}
```

With `ProjectName: "myproject"`, passing `"images"` to `UploadFile`,
`GetFile`, or `PresignGet` selects the `myproject-images` bucket.
`Ping` calls `HeadBucket` with `ProjectName` by default. Use
`WithHealthBucket` to supply a different full bucket name. Close the
`GetFile` body after reading it. Path-style addressing is enabled by
default, and `Client()` exposes the SDK client. Leave both static
credential fields empty to use the AWS credential chain. `InitGoS3` and
`GoS3Client` are deprecated.
