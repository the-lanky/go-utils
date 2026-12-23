# Development

Run these before every commit:

```sh
gofmt -l .
go build ./... && go vet ./... && go test -race ./...
```

## Examples

Every package has an `example_test.go` holding the examples from its README.
`go test` compiles all of them and runs those with an `// Output:` comment, so
a README example that no longer matches the API fails the build. When you
change a README example, change the matching `Example` function too.

## Integration tests

Integration tests run when the corresponding service is configured, and skip
otherwise:

```sh
docker run --rm -d -p 56379:6379 redis:7
GOREDIS_TEST_URL=redis://localhost:56379/0 go test -race ./goredis/

docker run --rm -d -p 55432:5432 -e POSTGRES_PASSWORD='p@ss word' postgres:16
GOPOSTGRES_TEST_URL='postgres://postgres:p%40ss%20word@localhost:55432/postgres?sslmode=disable' go test -race ./db/...

docker run --rm -d -p 127.0.0.1:55672:5672 rabbitmq:4-alpine
GORABBIT_TEST_URL=amqp://guest:guest@127.0.0.1:55672/ go test -race ./gorabbit/

docker run --rm -d -p 127.0.0.1:59000:9000 chainguard/minio server /data
GOMINIO_TEST_URL=http://minioadmin:minioadmin@127.0.0.1:59000 \
GOS3_TEST_URL=http://minioadmin:minioadmin@127.0.0.1:59000 \
  go test -race ./gominio/ ./aws/gos3/

docker run --rm -d -p 127.0.0.1:51025:1025 -p 127.0.0.1:58025:8025 axllent/mailpit
GOMAIL_TEST_SMTP=127.0.0.1:51025 GOMAIL_TEST_MAILPIT=http://127.0.0.1:58025 \
  go test -race ./gomail/
```

- One MinIO server covers gominio and gos3, since gos3 talks to any
  S3-compatible endpoint. Each test creates its own buckets and removes them.
  The official `minio/minio` and `quay.io/minio/minio` images can no longer be
  pulled, so the command uses `chainguard/minio`.
- The gomail tests send real mail to Mailpit and read it back through its HTTP
  API, so they check the subject, recipients, HTML body and attachments.
  `GOMAIL_TEST_MAILPIT` defaults to port 8025 on the SMTP host.
