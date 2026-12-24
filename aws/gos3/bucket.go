package gos3

import (
	"context"
	"errors"
	"io"
	"iter"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/the-lanky/go-utils/v3/gostorage"
)

var _ gostorage.Bucket = (*Bucket)(nil)

// Bucket reads and writes the objects of one bucket and satisfies
// gostorage.Bucket.
type Bucket struct {
	client *s3.Client
	name   string
}

// Bucket returns a handle for a bucket named like the other methods do:
// ProjectName and name joined with "-" ("myproject-images"), ProjectName
// alone when name is empty, or name alone when there is no ProjectName.
// The handle does not check that the bucket exists.
func (g *Client) Bucket(name string) *Bucket {
	return &Bucket{client: g.client, name: bucketName(g.conf.ProjectName, name)}
}

// Name returns the bucket name.
func (b *Bucket) Name() string { return b.name }

// Put stores r under key through the S3 upload manager, which also handles
// readers that can't seek and large objects. size may be -1 when it is
// unknown. LastModified is not returned; use Stat when you need it.
func (b *Bucket) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) (gostorage.ObjectInfo, error) {
	var counter *countingReader
	if size < 0 {
		counter = &countingReader{r: r}
		r = counter
	}
	input := &s3.PutObjectInput{Bucket: aws.String(b.name), Key: aws.String(key), Body: r}
	if contentType != "" {
		input.ContentType = aws.String(contentType)
	}
	res, err := manager.NewUploader(b.client).Upload(ctx, input)
	if err != nil {
		return gostorage.ObjectInfo{}, err
	}
	if counter != nil {
		size = counter.n
	}
	return gostorage.ObjectInfo{
		Key: key, Size: size, ContentType: contentType, ETag: etag(res.ETag),
	}, nil
}

// Get opens the object for reading.
func (b *Bucket) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	res, err := b.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(b.name), Key: aws.String(key)})
	if err != nil {
		return nil, notFound(err)
	}
	return res.Body, nil
}

// Stat returns the object's metadata.
func (b *Bucket) Stat(ctx context.Context, key string) (gostorage.ObjectInfo, error) {
	res, err := b.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(b.name), Key: aws.String(key)})
	if err != nil {
		return gostorage.ObjectInfo{}, notFound(err)
	}
	return gostorage.ObjectInfo{
		Key: key, Size: aws.ToInt64(res.ContentLength), ContentType: aws.ToString(res.ContentType),
		ETag: etag(res.ETag), LastModified: aws.ToTime(res.LastModified),
	}, nil
}

// Delete removes the object. Deleting a missing key is not an error.
func (b *Bucket) Delete(ctx context.Context, key string) error {
	_, err := b.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(b.name), Key: aws.String(key)})
	return err
}

// List yields the objects whose keys start with prefix, in key order,
// fetching a page of up to 1000 at a time.
func (b *Bucket) List(ctx context.Context, prefix string) iter.Seq2[gostorage.ObjectInfo, error] {
	return func(yield func(gostorage.ObjectInfo, error) bool) {
		pages := s3.NewListObjectsV2Paginator(b.client, &s3.ListObjectsV2Input{
			Bucket: aws.String(b.name), Prefix: aws.String(prefix),
		})
		for pages.HasMorePages() {
			page, err := pages.NextPage(ctx)
			if err != nil {
				yield(gostorage.ObjectInfo{}, err)
				return
			}
			for _, obj := range page.Contents {
				info := gostorage.ObjectInfo{
					Key: aws.ToString(obj.Key), Size: aws.ToInt64(obj.Size),
					ETag: etag(obj.ETag), LastModified: aws.ToTime(obj.LastModified),
				}
				if !yield(info, nil) {
					return
				}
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
	res, err := s3.NewPresignClient(b.client).PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(b.name), Key: aws.String(key),
	}, s3.WithPresignExpires(expiry))
	if err != nil {
		return "", err
	}
	return res.URL, nil
}

// PresignPut returns an upload URL valid for expiry (one second to seven
// days). The upload is a plain HTTP PUT of the object body.
func (b *Bucket) PresignPut(ctx context.Context, key string, expiry time.Duration) (string, error) {
	if err := checkExpiry(expiry); err != nil {
		return "", err
	}
	res, err := s3.NewPresignClient(b.client).PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(b.name), Key: aws.String(key),
	}, s3.WithPresignExpires(expiry))
	if err != nil {
		return "", err
	}
	return res.URL, nil
}

func notFound(err error) error {
	var noSuchKey *types.NoSuchKey
	var notFound *types.NotFound // HEAD responses carry no error body
	if errors.As(err, &noSuchKey) || errors.As(err, &notFound) {
		return gostorage.NotFound(err)
	}
	return err
}

// etag drops the quotes S3 puts around ETags, as minio-go does.
func etag(value *string) string { return strings.Trim(aws.ToString(value), `"`) }

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}
