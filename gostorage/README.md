# gostorage

One object storage interface for MinIO and S3. `gominio` and `gos3` both
return a `gostorage.Bucket`, so services can store files without caring which
one is behind it. The package uses only the standard library.

`github.com/the-lanky/go-utils/v3/gostorage`

```go
package example

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/the-lanky/go-utils/v3/gostorage"
)

// Invoices works with any gostorage.Bucket: gominio's or gos3's.
type Invoices struct{ files gostorage.Bucket }

func (s Invoices) Save(ctx context.Context, id, pdf string) error {
	_, err := s.files.Put(ctx, "invoices/"+id+".pdf", strings.NewReader(pdf), int64(len(pdf)), "application/pdf")
	return err
}

func (s Invoices) DownloadLink(ctx context.Context, id string) (string, error) {
	key := "invoices/" + id + ".pdf"
	if _, err := s.files.Stat(ctx, key); errors.Is(err, gostorage.ErrNotFound) {
		return "", errors.New("no such invoice")
	} else if err != nil {
		return "", err
	}
	return s.files.PresignGet(ctx, key, 15*time.Minute)
}

func (s Invoices) TotalSize(ctx context.Context) (int64, error) {
	var total int64
	for info, err := range s.files.List(ctx, "invoices/") {
		if err != nil {
			return 0, err
		}
		total += info.Size
	}
	return total, nil
}
```

Get a bucket from either client in `main`:

```go
var files gostorage.Bucket = minioClient.Bucket("") // gominio: "" is the ProjectName bucket
files = s3Client.Bucket("invoices")                 // gos3: "<ProjectName>-invoices"
```

## Bucket

| Method | Does |
|---|---|
| `Name()` | the bucket name on the server |
| `Put(ctx, key, r, size, contentType)` | store `r` under `key`; `size` may be `-1` when unknown |
| `Get(ctx, key)` | open the object for reading; the caller closes it |
| `Stat(ctx, key)` | size, content type, ETag and last-modified time, without reading the object |
| `Delete(ctx, key)` | remove the object; a missing key is not an error |
| `List(ctx, prefix)` | iterate over objects whose keys start with `prefix`, in key order |
| `PresignGet(ctx, key, expiry)` | a URL that downloads the object without credentials |
| `PresignPut(ctx, key, expiry)` | a URL that accepts an HTTP `PUT` of the object body, for uploads straight from a browser |

- Keys are slash-separated paths such as `invoices/2026/12.pdf`.
- `Get` and `Stat` on a missing key return an error that matches
  `gostorage.ErrNotFound` with `errors.Is`. The SDK's own error is still
  reachable with `errors.As`.
- `List` fetches pages as the loop goes, so a large bucket never loads into
  memory, and `break` stops it. A failed page is yielded as an error and ends
  the loop.
- Presign expiry must be between one second and seven days.
- `ContentType` is empty in `List` results, and gos3's `Put` doesn't return
  `LastModified`; call `Stat` when you need them.

The raw SDK clients stay reachable through `Client()` on each package, for
anything the interface doesn't cover.
