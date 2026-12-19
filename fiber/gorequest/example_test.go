package gorequest_test

import (
	"fmt"
	"io"
	"net/http/httptest"
	"strings"

	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/go-ozzo/ozzo-validation/v4/is"
	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/fiber/goerror"
	"github.com/the-lanky/go-utils/v3/fiber/gorequest"
	"go.uber.org/zap"
)

type orderItem struct {
	Quantity int `json:"qty"`
}

func (i orderItem) Validate() error {
	return validation.ValidateStruct(&i,
		validation.Field(&i.Quantity, validation.Min(1)),
	)
}

type createOrder struct {
	Email string      `json:"email"`
	Items []orderItem `json:"items"`
}

// Ozzo calls Validate on each element of Items, so no validation.Each is
// needed. Rules other than Required skip zero values: qty 0 passes Min(1).
func (in *createOrder) Validate() error {
	return validation.ValidateStruct(in,
		validation.Field(&in.Email, validation.Required, is.Email),
		validation.Field(&in.Items, validation.Required),
	)
}

func ExampleBind() {
	app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(zap.NewNop())})
	app.Post("/orders", func(c fiber.Ctx) error {
		order, err := gorequest.Bind[createOrder](c)
		if err != nil {
			return err // 400 for a parse error, 422 for a validation error
		}
		return c.Status(fiber.StatusCreated).JSON(order)
	})

	req := httptest.NewRequest("POST", "/orders",
		strings.NewReader(`{"email":"a@example.com","items":[{"qty":1},{"qty":-1}]}`))
	req.Header.Set("Content-Type", "application/json")
	res, _ := app.Test(req)
	body, _ := io.ReadAll(res.Body)
	fmt.Println(res.StatusCode, string(body))
	// Output: 422 {"message":"Validation failed","data":{"items":[null,{"qty":"must be no less than 1"}]},"code":422,"type":"Unprocessable Entity"}
}

func ExamplePage() {
	app := fiber.New()
	app.Get("/orders", func(c fiber.Ctx) error {
		page := gorequest.Page(c, gorequest.WithAllowedSort("createdAt", "name"))
		return c.JSON(page)
	})

	res, _ := app.Test(httptest.NewRequest("GET", "/orders?page=3&perPage=500&sort=-createdAt,secret,name", nil))
	body, _ := io.ReadAll(res.Body)
	fmt.Println(string(body))
	// Output: {"Page":3,"PerPage":100,"Offset":200,"Sort":[{"Field":"createdAt","Desc":true},{"Field":"name","Desc":false}]}
}
