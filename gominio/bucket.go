package gominio

import (
	"context"
	"fmt"
	"io"
	"iter"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/the-lanky/go-utils/v3/gostorage"
)

var _ gostorage.Bucket = (*Bucket)(nil)

// Bucket reads and writes the objects of one bucket and satisfies
// gostorage.Bucket.
type Bucket struct {
	client *minio.Client
	name   string
}

// Bucket returns a handle for the named bucket. An empty name means the
// configured ProjectName bucket. The handle does not check that the bucket
// exists.
func (g *Client) Bucket(name string) *Bucket {
	if name == "" {
		name = g.conf.ProjectName
	}
	return &Bucket{client: g.client, name: name}
}

// Name returns the bucket name.
func (b *Bucket) Name() string { return b.name }

// Put stores r under key. size may be -1 when it is unknown; the upload
// then streams in parts. An empty contentType is stored as
// application/octet-stream.
func (b *Bucket) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) (gostorage.ObjectInfo, error) {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	info, err := b.client.PutObject(ctx, b.name, key, r, size, minio.PutObjectOptions{ContentType: contentType})
	if err != nil {
		return gostorage.ObjectInfo{}, err
	}
	return gostorage.ObjectInfo{
		Key: info.Key, Size: info.Size, ContentType: contentType, ETag: info.ETag, LastModified: info.LastModified,
	}, nil
}

// Get opens the object for reading. A missing object is reported here, not
// on the first read.
func (b *Bucket) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	obj, err := b.client.GetObject(ctx, b.name, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, notFound(err)
	}
	if _, err := obj.Stat(); err != nil {
		obj.Close()
		return nil, notFound(err)
	}
	return obj, nil
}

// Stat returns the object's metadata.
func (b *Bucket) Stat(ctx context.Context, key string) (gostorage.ObjectInfo, error) {
	info, err := b.client.StatObject(ctx, b.name, key, minio.StatObjectOptions{})
	if err != nil {
		return gostorage.ObjectInfo{}, notFound(err)
	}
	return objectInfo(info), nil
}

// Delete removes the object. Deleting a missing key is not an error.
func (b *Bucket) Delete(ctx context.Context, key string) error {
	return b.client.RemoveObject(ctx, b.name, key, minio.RemoveObjectOptions{})
}

// List yields the objects whose keys start with prefix, in key order.
func (b *Bucket) List(ctx context.Context, prefix string) iter.Seq2[gostorage.ObjectInfo, error] {
	return func(yield func(gostorage.ObjectInfo, error) bool) {
		// Cancelling stops the SDK's listing goroutine when the loop breaks.
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		for info := range b.client.ListObjects(ctx, b.name, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
			if info.Err != nil {
				yield(gostorage.ObjectInfo{}, info.Err)
				return
			}
			if !yield(objectInfo(info), nil) {
				return
			}
		}
	}
}

// PresignGet returns a download URL valid for expiry (one second to seven
// days).
func (b *Bucket) PresignGet(ctx context.Context, key string, expiry time.Duration) (string, error) {
	if err := checkExpiry(expiry); err != nil {
		return "", err
	}
	u, err := b.client.PresignedGetObject(ctx, b.name, key, expiry, nil)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// PresignPut returns an upload URL valid for expiry (one second to seven
// days). The upload is a plain HTTP PUT of the object body.
func (b *Bucket) PresignPut(ctx context.Context, key string, expiry time.Duration) (string, error) {
	if err := checkExpiry(expiry); err != nil {
		return "", err
	}
	u, err := b.client.PresignedPutObject(ctx, b.name, key, expiry)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

func checkExpiry(expiry time.Duration) error {
	if expiry < time.Second || expiry > 7*24*time.Hour {
		return fmt.Errorf("gominio: presign expiry must be between one second and seven days")
	}
	return nil
}

func notFound(err error) error {
	if code := minio.ToErrorResponse(err).Code; code == "NoSuchKey" {
		return gostorage.NotFound(err)
	}
	return err
}

func objectInfo(info minio.ObjectInfo) gostorage.ObjectInfo {
	return gostorage.ObjectInfo{
		Key: info.Key, Size: info.Size, ContentType: info.ContentType, ETag: info.ETag, LastModified: info.LastModified,
	}
}
