# gohttp

Call HTTP services with typed JSON helpers, retries, and request ID forwarding.

`github.com/the-lanky/go-utils/v3/gohttp`

Build one client per upstream service and reuse it. Pass `c.Context()` from
Fiber so the request ID set by `gomiddleware.RequestID` is forwarded.

```go
package example

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/the-lanky/go-utils/v3/gohttp"
	"go.uber.org/zap"
)

type product struct {
	Name string `json:"name"`
}

func newCatalogClient(baseURL string, log *zap.Logger) (*gohttp.Client, error) {
	return gohttp.New(gohttp.Config{
		BaseURL: baseURL, // "https://catalog.internal/v1/": relative paths go under it
		Timeout: 3 * time.Second,
		Headers: http.Header{"X-Service": {"orders"}},
		Retries: 2,
	}, log)
}

func fetchProduct(ctx context.Context, client *gohttp.Client) (product, bool, error) {
	p, err := gohttp.GetJSON[product](ctx, client, "products/42")
	var se *gohttp.StatusError
	if errors.As(err, &se) && se.Status == http.StatusNotFound {
		return product{}, false, nil
	}
	return p, err == nil, err
}
```

- `GetJSON[Res]` and `PostJSON[Req, Res]` encode and decode JSON. A non-2xx
  response returns a `*gohttp.StatusError` with `Status`, up to 64 KiB of
  `Body`, and `Truncated`.
- `Do(req)` sends a standard `*http.Request` with the same retries, headers
  and logging; close the returned body yourself.
- `HTTP()` returns the underlying `*http.Client`.
- Relative paths resolve under the base URL directory, so end `BaseURL` with
  `/` when it has a path.

## Config

| Field | Key | Default | Meaning |
|---|---|---|---|
| `BaseURL` | `baseURL` | none | base for relative paths |
| `Timeout` | `timeout` | `10s` | per attempt |
| `Headers` | `headers` | none | sent with every request |
| `Retries` | `retries` | `0` | extra attempts after the first |
| `RetryNonIdempotent` | `retryNonIdempotent` | `false` | also retry POST and other non-idempotent methods |
| `MinBackoff` | `minBackoff` | `100ms` | first retry wait |
| `MaxBackoff` | `maxBackoff` | `2s` | longest retry wait |

Retries use exponential backoff with jitter, on 5xx, 429 and network errors.
On 429 the client waits at least as long as a valid `Retry-After` asks.
Retries apply only to idempotent methods with replayable bodies, unless
`RetryNonIdempotent` is set. Use the request context to bound the total time
across attempts and waits.

## Options

| Option | Effect |
|---|---|
| `WithHTTPClient(c)` | use your own `*http.Client`, for a custom transport or redirect policy |
| `WithLogOptions(opts...)` | redact more query keys in the logs |
| `WithRequestIDForwarding(false)` | stop sending `X-Request-ID` |

Redirect responses are returned as they are by default. Each attempt is
logged with the redacted URL, method, status and timing. The client has no
`Ping` or `Close`, so it is not registered with goapp.
