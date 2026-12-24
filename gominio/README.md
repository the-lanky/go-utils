# gominio

Upload and download objects in a MinIO bucket.

`github.com/the-lanky/go-utils/v3/gominio`

```go
package example

import (
	"context"
	"io"
	"mime/multipart"

	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/gominio"
)

func setup(ctx context.Context, app *goapp.App) (*gominio.Client, error) {
	client, err := gominio.Open(ctx, gominio.GoMinioConfig{
		Endpoint: "localhost:9000", AccessKey: "minio", SecretKey: "minio123",
		ProjectName: "myproject", // the bucket; it must already exist
	}, app.Logger())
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
	// Stored as myproject/avatars/<id><ext>.
	return client.UploadFile(ctx, "avatars", info.ID+info.Ext, info.Buffer, info.Size, info.MimeType)
}

func serveAvatar(ctx context.Context, client *gominio.Client, key string, w io.Writer) error {
	body, err := client.GetObject(ctx, "avatars", key) // a stream; nothing on disk
	if err != nil {
		return err
	}
	defer body.Close()
	_, err = io.Copy(w, body)
	return err
}
```

## Config

| Field | Key | Meaning |
|---|---|---|
| `Endpoint` | `endpoint` | `host:port` of the MinIO server, without a scheme |
| `AccessKey`, `SecretKey` | `accessKey`, `secretKey` | static credentials |
| `UseSSL` | `useSSL` | connect over HTTPS |
| `ProjectName` | `projectName` | the bucket every call uses; it must exist |
| `Location` | `location` | currently unused |

`WithMinioOptions(func(*minio.Options))` adjusts the SDK options, for example
the region or transport.

## Objects

All objects go in the `ProjectName` bucket. The `location` argument of
`UploadFile` and `GetFile` is a folder (key prefix) inside it, so
`UploadFile(ctx, "avatars", "a.png", ...)` writes `myproject/avatars/a.png`.

> **Note:** this differs from [gos3](../aws/gos3/README.md), where the same
> argument selects the bucket `<ProjectName>-<bucket>`.

- `MExtractFileInfo(fileHeader)` and `ExtractFileInfo(*os.File)` read an
  upload into memory and return its bytes, size, MIME type, extension and a
  new UUID for `ID`.
- `UploadFile(ctx, location, key, bytes, size, contentType)` uploads and
  returns the stored location.
- `GetObject(ctx, location, key)` returns the object as a stream, like gos3's
  `GetFile`. It checks that the object exists first, so a missing object is an
  error right away. Close the reader after use.
- `GetFile(ctx, location, key)` downloads the whole object into a temporary
  file and returns it open. Close it and remove it when finished. Prefer
  `GetObject` unless you need a real file.

## gostorage.Bucket

`Bucket(name)` returns a handle that satisfies
[`gostorage.Bucket`](../gostorage/README.md): `Put` from any `io.Reader`,
`Get`, `Stat`, `Delete`, `List` by prefix, `PresignGet` and `PresignPut`. An
empty name means the `ProjectName` bucket; any other name is used as is.

```go
files := client.Bucket("")
info, err := files.Stat(ctx, "docs/hello.txt") // errors.Is(err, gostorage.ErrNotFound)
```

## Lifecycle

`Ping` checks that the bucket exists with `BucketExists`. `Close` closes
idle HTTP connections. `Client()` returns the
MinIO SDK client for anything else.

## Deprecated

`InitGoMinio` and the `GoMinioClient` global still work. Use `Open` (or `New`,
which stops the program on failure) and keep the returned client.
