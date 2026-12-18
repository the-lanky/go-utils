// Package gorequest binds and validates Fiber requests and parses pagination.
package gorequest

import (
	"context"
	"reflect"

	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/fiber/goerror"
)

// Bind fills T from the request body, query and route params in that order.
// Later sources take precedence when they bind the same field. It validates
// the result with Ozzo, preferring context-aware validation when available.
func Bind[T any](c fiber.Ctx) (T, error) {
	var request, zero T
	value := reflect.ValueOf(&request).Elem()
	var target any = &request
	if value.Kind() == reflect.Pointer {
		value.Set(reflect.New(value.Type().Elem()))
		target = value.Interface()
	}

	binder := c.Bind()
	if len(c.Request().Body()) > 0 {
		initMap(indirect(value))
		if err := binder.Body(target); err != nil {
			return zero, goerror.ComposeClientError(goerror.BAD_REQUEST, err)
		}
	}
	hasQuery := c.Request().URI().QueryArgs().Len() > 0
	hasParams := len(c.Route().Params) > 0
	if hasQuery || hasParams {
		initMap(indirect(value))
	}
	if hasQuery {
		if err := binder.Query(target); err != nil {
			return zero, goerror.ComposeClientError(goerror.BAD_REQUEST, err)
		}
	}
	if hasParams {
		if err := binder.URI(target); err != nil {
			return zero, goerror.ComposeClientError(goerror.BAD_REQUEST, err)
		}
	}

	if err := validate(c.Context(), target); err != nil {
		data, internalErr := validationData(err, value)
		if internalErr != nil {
			return zero, internalErr
		}
		clientErr := goerror.ComposeClientError(goerror.VALIDATION_ERROR, nil)
		clientErr.SetServerMessage(data)
		return zero, clientErr
	}
	return request, nil
}

// Fiber's form, query and URI binders assign into maps in place.
func initMap(value reflect.Value) {
	if value.Kind() == reflect.Map && value.IsNil() && value.CanSet() {
		value.Set(reflect.MakeMap(value.Type()))
	}
}

func validate(ctx context.Context, target any) error {
	switch v := target.(type) {
	case validation.ValidatableWithContext:
		return v.ValidateWithContext(ctx)
	case validation.Validatable:
		return v.Validate()
	default:
		return nil
	}
}
