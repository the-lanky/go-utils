# Development

```sh
go build ./... && go vet ./... && go test -race ./...
```

Integration tests run when the corresponding service is configured:

```sh
docker run --rm -d -p 56379:6379 redis:7
GOREDIS_TEST_URL=redis://localhost:56379/0 go test -race ./goredis/

docker run --rm -d -p 55432:5432 -e POSTGRES_PASSWORD='p@ss word' postgres:16
GOPOSTGRES_TEST_URL='postgres://postgres:p%40ss%20word@localhost:55432/postgres?sslmode=disable' go test -race ./db/...

docker run --rm -d -p 127.0.0.1:55672:5672 rabbitmq:4-alpine
GORABBIT_TEST_URL=amqp://guest:guest@127.0.0.1:55672/ go test -race ./gorabbit/
```
