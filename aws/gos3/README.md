# gos3

Upload or download S3 objects and generate presigned download URLs.

`github.com/the-lanky/go-utils/v3/aws/gos3`

```go
package example

import (
	"context"
	"io"
	"mime/multipart"
	"time"

	"github.com/the-lanky/go-utils/v3/aws/gos3"
	"github.com/the-lanky/go-utils/v3/goapp"
)

func setup(ctx context.Context, app *goapp.App) (*gos3.Client, error) {
	client, err := gos3.Open(ctx, gos3.GoS3Config{
		Region: "ap-southeast-1", ProjectName: "myproject",
		// BaseEndpoint: "http://localhost:4566", // LocalStack or MinIO
	}, app.Logger(), gos3.WithHealthBucket("myproject-images"))
	if err != nil {
		return nil, err
	}
	app.Register("s3", client)
	return client, nil
}

func images(ctx context.Context, client *gos3.Client, file multipart.File) (string, error) {
	if _, err := client.UploadFile(ctx, "images", "a.png", file); err != nil { // bucket myproject-images
		return "", err
	}

	body, err := client.GetFile(ctx, "images", "a.png")
	if err != nil {
		return "", err
	}
	defer body.Close()
	_, _ = io.Copy(io.Discard, body)

	return client.PresignGet(ctx, "images", "a.png", 15*time.Minute)
}
```

## Config

| Field | Key | Meaning |
|---|---|---|
| `Region` | `region` | AWS region |
| `BaseEndpoint` | `baseEndpoint` | custom endpoint, for LocalStack, MinIO or another S3-compatible store |
| `AccessKeyID`, `SecretAccessKey` | `accessKeyID`, `secretAccessKey` | static credentials; leave both empty to use the AWS credential chain (environment, profile, IAM role) |
| `ProjectName` | `projectName` | bucket name prefix |

Path-style addressing is on by default. `WithS3Options(func(*s3.Options))`
changes it or any other SDK option.

## Objects

The bucket argument is joined to `ProjectName` with `-`: with
`ProjectName: "myproject"`, passing `"images"` to `UploadFile`, `GetFile` or
`PresignGet` uses the bucket `myproject-images`.

> **Note:** this differs from [gominio](../../gominio/README.md), where the
> same argument is a folder inside one bucket.

- `UploadFile(ctx, bucket, key, multipart.File)` uploads with the S3 upload
  manager (multipart for large files).
- `GetFile(ctx, bucket, key)` returns the object body as a stream. Close it
  after reading.
- `PresignGet(ctx, bucket, key, expiry)` returns a temporary download URL.

## gostorage.Bucket

`Bucket(name)` returns a handle that satisfies
[`gostorage.Bucket`](../../gostorage/README.md): `Put` from any `io.Reader`,
`Get`, `Stat`, `Delete`, `List` by prefix, `PresignGet` and `PresignPut`. The
bucket is named like the other methods: `ProjectName` and `name` joined with
`-`, or `ProjectName` alone when `name` is empty. `Put` uses the upload
manager, so it accepts readers that can't seek and an unknown size (`-1`).

```go
files := client.Bucket("files") // "<ProjectName>-files"
link, err := files.PresignPut(ctx, "uploads/avatar.png", 10*time.Minute)
```

## Lifecycle

`Ping` calls `HeadBucket` on `ProjectName`, or on the full bucket name given
to `WithHealthBucket`. `Close` closes idle HTTP connections. `Client()` returns the SDK client for anything else.

## Deprecated

`InitGoS3` and the `GoS3Client` global still work. Use `Open` (or `New`, which
stops the program on failure) and keep the returned client.
