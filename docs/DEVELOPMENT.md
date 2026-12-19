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
```

gominio, gos3 and gomail have unit tests only; there are no integration tests
against MinIO, S3 or an SMTP server.
