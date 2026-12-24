// Package storagetest is a conformance suite for gostorage.Bucket
// implementations. The gominio and gos3 integration tests run it against a
// real server.
package storagetest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/the-lanky/go-utils/v3/gostorage"
)

// Run checks b against the gostorage.Bucket contract. b must be an empty,
// existing bucket.
func Run(t *testing.T, b gostorage.Bucket) {
	ctx := context.Background()

	t.Run("PutGetStat", func(t *testing.T) {
		content := []byte("hello storage")
		info, err := b.Put(ctx, "docs/hello.txt", bytes.NewReader(content), int64(len(content)), "text/plain")
		if err != nil {
			t.Fatal(err)
		}
		if info.Key != "docs/hello.txt" || info.Size != int64(len(content)) || info.ETag == "" {
			t.Fatalf("Put returned %+v", info)
		}
		if got := read(t, b, "docs/hello.txt"); !bytes.Equal(got, content) {
			t.Fatalf("Get read %q, want %q", got, content)
		}
		stat, err := b.Stat(ctx, "docs/hello.txt")
		if err != nil {
			t.Fatal(err)
		}
		if stat.Size != int64(len(content)) || stat.ContentType != "text/plain" || stat.ETag != info.ETag || stat.LastModified.IsZero() {
			t.Fatalf("Stat returned %+v, Put returned %+v", stat, info)
		}
	})

	t.Run("PutUnknownSize", func(t *testing.T) {
		content := bytes.Repeat([]byte("abc"), 1000)
		// Hide Seek and ReadAt so the client can't learn the size.
		r := struct{ io.Reader }{bytes.NewReader(content)}
		info, err := b.Put(ctx, "stream.bin", r, -1, "")
		if err != nil {
			t.Fatal(err)
		}
		if info.Size != int64(len(content)) {
			t.Fatalf("Put Size = %d, want %d", info.Size, len(content))
		}
		if got := read(t, b, "stream.bin"); !bytes.Equal(got, content) {
			t.Fatal("Get did not return what Put stored")
		}
	})

	t.Run("MissingObject", func(t *testing.T) {
		if _, err := b.Get(ctx, "missing.txt"); !errors.Is(err, gostorage.ErrNotFound) {
			t.Fatalf("Get: want ErrNotFound, got %v", err)
		}
		if _, err := b.Stat(ctx, "missing.txt"); !errors.Is(err, gostorage.ErrNotFound) {
			t.Fatalf("Stat: want ErrNotFound, got %v", err)
		}
	})

	t.Run("Delete", func(t *testing.T) {
		put(t, b, "trash.txt", "x")
		if err := b.Delete(ctx, "trash.txt"); err != nil {
			t.Fatal(err)
		}
		if _, err := b.Stat(ctx, "trash.txt"); !errors.Is(err, gostorage.ErrNotFound) {
			t.Fatalf("Stat after Delete: want ErrNotFound, got %v", err)
		}
		if err := b.Delete(ctx, "never-existed.txt"); err != nil {
			t.Fatalf("Delete of a missing key: %v", err)
		}
	})

	t.Run("List", func(t *testing.T) {
		for _, key := range []string{"list/c.txt", "list/a.txt", "list/sub/b.txt", "listing.txt"} {
			put(t, b, key, key)
		}
		var keys []string
		for info, err := range b.List(ctx, "list/") {
			if err != nil {
				t.Fatal(err)
			}
			if info.Size != int64(len(info.Key)) || info.LastModified.IsZero() {
				t.Fatalf("List item %+v", info)
			}
			keys = append(keys, info.Key)
		}
		if want := []string{"list/a.txt", "list/c.txt", "list/sub/b.txt"}; !slices.Equal(keys, want) {
			t.Fatalf("List(list/) = %v, want %v", keys, want)
		}

		count := 0
		for _, err := range b.List(ctx, "list/") {
			if err != nil {
				t.Fatal(err)
			}
			count++
			break
		}
		if count != 1 {
			t.Fatalf("breaking out of List yielded %d items, want 1", count)
		}

		for info, err := range b.List(ctx, "nothing-here/") {
			t.Fatalf("List of an empty prefix yielded %+v, %v", info, err)
		}
	})

	t.Run("Presign", func(t *testing.T) {
		put(t, b, "shared.txt", "shared content")
		link, err := b.PresignGet(ctx, "shared.txt", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if status, body := do(t, http.MethodGet, link, nil); status != http.StatusOK || body != "shared content" {
			t.Fatalf("presigned GET: %d %q", status, body)
		}

		upload, err := b.PresignPut(ctx, "uploaded.txt", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if status, body := do(t, http.MethodPut, upload, strings.NewReader("from a browser")); status != http.StatusOK {
			t.Fatalf("presigned PUT: %d %q", status, body)
		}
		if got := read(t, b, "uploaded.txt"); string(got) != "from a browser" {
			t.Fatalf("object after presigned PUT = %q", got)
		}

		for _, expiry := range []time.Duration{0, 8 * 24 * time.Hour} {
			if _, err := b.PresignGet(ctx, "shared.txt", expiry); err == nil {
				t.Fatalf("PresignGet with expiry %v: want an error", expiry)
			}
			if _, err := b.PresignPut(ctx, "shared.txt", expiry); err == nil {
				t.Fatalf("PresignPut with expiry %v: want an error", expiry)
			}
		}
	})
}

func put(t *testing.T, b gostorage.Bucket, key, content string) {
	t.Helper()
	if _, err := b.Put(context.Background(), key, strings.NewReader(content), int64(len(content)), "text/plain"); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, b gostorage.Bucket, key string) []byte {
	t.Helper()
	r, err := b.Get(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func do(t *testing.T, method, target string, body io.Reader) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, target, body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(got)
}
