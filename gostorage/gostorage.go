// Package gostorage is a small object storage interface that gominio and
// gos3 both satisfy, so a service can work with MinIO or S3 through the same
// code. It depends only on the standard library.
//
// Get a Bucket from a client and pass it around:
//
//	var files gostorage.Bucket = minioClient.Bucket("") // or s3Client.Bucket("files")
package gostorage

import (
	"context"
	"errors"
	"io"
	"iter"
	"time"
)

// ErrNotFound matches, with errors.Is, the error Get and Stat return for a
// missing object. The underlying SDK error stays reachable with errors.As.
var ErrNotFound = errors.New("gostorage: object not found")

// ObjectInfo describes a stored object.
type ObjectInfo struct {
	Key          string
	Size         int64
	ContentType  string // empty in List results
	ETag         string
	LastModified time.Time
}

// Bucket reads and writes the objects of one bucket. Keys are
// slash-separated paths such as "invoices/2026/12.pdf".
type Bucket interface {
	// Name returns the bucket name on the server.
	Name() string
	// Put stores r under key, replacing any existing object. size may be -1
	// when it is unknown. contentType may be empty.
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) (ObjectInfo, error)
	// Get opens the object for reading. The caller closes it.
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	// Stat returns the object's metadata without reading it.
	Stat(ctx context.Context, key string) (ObjectInfo, error)
	// Delete removes the object. Deleting a missing key is not an error.
	Delete(ctx context.Context, key string) error
	// List yields the objects whose keys start with prefix, in key order,
	// fetching pages as it goes. Breaking out of the loop stops the listing.
	// A failed page is yielded as an error and ends the listing.
	List(ctx context.Context, prefix string) iter.Seq2[ObjectInfo, error]
	// PresignGet returns a URL that downloads the object without
	// credentials until expiry.
	PresignGet(ctx context.Context, key string, expiry time.Duration) (string, error)
	// PresignPut returns a URL that accepts an HTTP PUT of the object body
	// without credentials until expiry.
	PresignPut(ctx context.Context, key string, expiry time.Duration) (string, error)
}

// NotFound wraps err so that it matches ErrNotFound while keeping err
// reachable. It is meant for Bucket implementations.
func NotFound(err error) error {
	return &notFoundError{err: err}
}

type notFoundError struct{ err error }

func (e *notFoundError) Error() string { return ErrNotFound.Error() + ": " + e.err.Error() }

func (e *notFoundError) Unwrap() []error { return []error{ErrNotFound, e.err} }
