package goresponse_test

import (
	"fmt"
	"io"
	"net/http/httptest"

	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/fiber/gorequest"
	"github.com/the-lanky/go-utils/v3/fiber/goresponse"
)

func Example() {
	app := fiber.New()
	res := goresponse.NewGoResponseClient()
	app.Get("/orders", func(c fiber.Ctx) error {
		page := gorequest.Page(c)
		// Replace these with the current page of results and the full count.
		orders, total := []string{"A-1", "A-2"}, int64(12)
		meta := res.CreateMeta(page.Page, page.PerPage, int(total))
		return res.Jsonify(c, fiber.StatusOK, "OK", orders, meta)
	})

	r, _ := app.Test(httptest.NewRequest("GET", "/orders?page=2&perPage=10", nil))
	body, _ := io.ReadAll(r.Body)
	fmt.Println(string(body))
	// Output: {"message":"OK","data":["A-1","A-2"],"meta":{"page":2,"perPage":10,"total":12,"totalPage":2}}
}
