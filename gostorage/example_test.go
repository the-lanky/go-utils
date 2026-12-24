package gostorage_test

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

func Example() {
	// In main: files := minioClient.Bucket("") or s3Client.Bucket("files").
	var files gostorage.Bucket
	_ = Invoices{files: files}
}
