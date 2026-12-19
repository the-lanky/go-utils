# gominio

Upload and download objects in a MinIO bucket.

`github.com/the-lanky/go-utils/v3/gominio`

```go
package example

import (
	"context"
	"mime/multipart"

	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/gominio"
)

func registerMinio(ctx context.Context, app *goapp.App, conf gominio.GoMinioConfig) (*gominio.Client, error) {
	client, err := gominio.Open(ctx, conf, app.Logger())
	if err != nil {
		return nil, err
	}
	app.Register("minio", client)
	return client, nil
}

func uploadAvatar(ctx context.Context, client *gominio.Client, file *multipart.FileHeader) (*gominio.UploadFileResponse, error) {
	info, err := client.MExtractFileInfo(file)
	if err != nil {
		return nil, err
	}
	return client.UploadFile(ctx, "avatars", info.ID+info.Ext, info.Buffer, info.Size, info.MimeType)
}
```

`ProjectName` is the existing bucket that `Ping` checks with `BucketExists`.
`GetFile(ctx, location, key)` returns an open temporary file. Close it
and remove it when finished. `Client()` exposes the MinIO SDK client.
`InitGoMinio` and `GoMinioClient` are deprecated.
