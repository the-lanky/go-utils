package goerror_test

import (
	"errors"
	"fmt"
	"io"
	"net/http/httptest"

	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/fiber/goerror"
	"go.uber.org/zap"
)

// Codes 0 (UNKNOWN_ERROR), 400 (BAD_REQUEST) and 422 (VALIDATION_ERROR) are
// built in; pick other numbers for your own.
const ErrUserNotFound goerror.GoFiberErrorCode = 1001

func Example() {
	// Call once at startup with every custom code: each call replaces the
	// previous custom dictionary.
	goerror.RegisterGoFiberError(
		map[goerror.GoFiberErrorCode]*goerror.GoFiberErrorCommon{
			ErrUserNotFound: {ClientMessage: "User not found"},
		},
		map[goerror.GoFiberErrorCode]int{
			ErrUserNotFound: fiber.StatusNotFound,
		},
	)

	app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(zap.NewNop())})
	app.Get("/users/:id", func(c fiber.Ctx) error {
		// The wrapped error goes to the log, not to the client.
		return goerror.ComposeClientError(ErrUserNotFound, errors.New("no row for id 7"))
	})

	res, _ := app.Test(httptest.NewRequest("GET", "/users/7", nil))
	body, _ := io.ReadAll(res.Body)
	fmt.Println(res.StatusCode, string(body))
	// Output: 404 {"message":"User not found","data":null,"code":1001,"type":"Not Found"}
}
