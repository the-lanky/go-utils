package gohttp_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/the-lanky/go-utils/v3/gohttp"
	"go.uber.org/zap"
)

type product struct {
	Name string `json:"name"`
}

func Example() {
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/products/42" {
			http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
			return
		}
		w.Write([]byte(`{"name":"Teapot"}`))
	}))
	defer catalog.Close()

	// Reuse one client. The base URL ends in "/" so relative paths go under it.
	client, err := gohttp.New(gohttp.Config{
		BaseURL: catalog.URL + "/v1/",
		Timeout: 3 * time.Second,
		Headers: http.Header{"X-Service": {"orders"}},
		Retries: 2,
	}, zap.NewNop())
	if err != nil {
		panic(err)
	}

	// Pass c.Context() from a Fiber handler to forward its request ID.
	ctx := context.Background()
	p, err := gohttp.GetJSON[product](ctx, client, "products/42")
	fmt.Println(p.Name, err)

	_, err = gohttp.GetJSON[product](ctx, client, "products/7")
	var se *gohttp.StatusError
	if errors.As(err, &se) {
		fmt.Println(se.Status)
	}
	// Output:
	// Teapot <nil>
	// 404
}
