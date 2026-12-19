# gohttp

Call HTTP services with typed JSON helpers, retries, and request ID forwarding.

`github.com/the-lanky/go-utils/v3/gohttp`

Reuse a client across requests. Pass `c.Context()` from Fiber to forward the
request ID added by `gomiddleware.RequestID`.

```go
package example

import (
	"context"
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
		BaseURL: baseURL,
		Timeout: 3 * time.Second,
		Headers: http.Header{"X-Service": {"orders"}},
		Retries: 2,
	}, log)
}

func fetchProduct(ctx context.Context, client *gohttp.Client) (product, error) {
	return gohttp.GetJSON[product](ctx, client, "products/42")
}
```

`PostJSON[Req, Res]` encodes the request and decodes the response. Both JSON
helpers return a `*gohttp.StatusError` with the status code and up to 64 KiB
of the response body on a non-2xx response. Use `Do` for a standard
`*http.Request` and close the returned body yourself. Use `HTTP()` to access
the underlying client. Relative paths resolve under the base URL directory.

The default timeout is 10 seconds per attempt. Use the request context to
limit the total time spent across attempts and retry waits. Set `Retries`
to enable exponential backoff with jitter on 5xx, 429, and network errors.
On 429 the client waits at least as long as a valid `Retry-After` specifies.
Retries apply to idempotent methods with replayable bodies. To also retry
POST and other non-idempotent methods, set `RetryNonIdempotent`.

Redirect responses are returned by default. Use `WithHTTPClient` to supply
your own transport or redirect policy. Outbound logs include the redacted
URL, method, status, and timing. Use `WithLogOptions` to redact additional
query keys and `WithRequestIDForwarding(false)` to disable ID forwarding.
