package gorequest_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	validation "github.com/go-ozzo/ozzo-validation/v4"
	"github.com/go-ozzo/ozzo-validation/v4/is"
	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/fiber/goerror"
	"github.com/the-lanky/go-utils/v3/fiber/gorequest"
	"go.uber.org/zap"
)

type orderKey struct{}

type orderInput struct {
	ID      int               `json:"id" query:"id" uri:"id"`
	Source  string            `json:"source" query:"source"`
	Email   string            `json:"email"`
	Address address           `json:"address"`
	Items   []lineItem        `json:"items"`
	Labels  map[string]string `json:"labels"`
}

func (in *orderInput) ValidateWithContext(ctx context.Context) error {
	if ctx.Value(orderKey{}) != in.ID {
		return validation.NewError("id", "ID did not match context")
	}
	return validation.ValidateStructWithContext(ctx, in,
		validation.Field(&in.Email, validation.Required, is.Email),
		validation.Field(&in.Address),
		validation.Field(&in.Items, validation.Each()),
		validation.Field(&in.Labels, validation.Each(validation.Required)),
	)
}

func (*orderInput) Validate() error {
	return validation.NewError("context", "expected context-aware validation")
}

type address struct {
	PostalCode string `json:"postalCode,omitempty"`
}

func (a address) Validate() error {
	return validation.ValidateStruct(&a, validation.Field(&a.PostalCode, validation.Required))
}

type lineItem struct {
	Quantity int `json:"qty"`
}

func (i lineItem) Validate() error {
	return validation.ValidateStruct(&i, validation.Field(&i.Quantity, validation.Min(1)))
}

func TestBindValidationResponse(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(zap.NewNop())})
	app.Post("/orders/:id", func(c fiber.Ctx) error {
		c.SetContext(context.WithValue(c.Context(), orderKey{}, 3))
		order, err := gorequest.Bind[orderInput](c)
		if err != nil {
			return err
		}
		return c.JSON(order)
	})

	for _, tt := range []struct {
		name   string
		path   string
		body   string
		status int
		want   string
	}{
		{
			name:   "nested validation",
			path:   "/orders/3?id=2",
			body:   `{"id":1,"email":"bad","items":[{"qty":2},{"qty":-1},{"qty":3}],"labels":{"0":""}}`,
			status: 422,
			want:   `{"code":422,"message":"Validation failed","type":"Unprocessable Entity","data":{"email":"must be a valid email address","address":{"postalCode":"cannot be blank"},"items":[null,{"qty":"must be no less than 1"},null],"labels":{"0":"cannot be blank"}}}`,
		},
		{
			name:   "malformed body",
			path:   "/orders/3",
			body:   `{"email":`,
			status: 400,
			want:   `{"code":400,"message":"Bad request","type":"Bad Request","data":null}`,
		},
		{
			name:   "malformed query",
			path:   "/orders/3?id=bad",
			status: 400,
			want:   `{"code":400,"message":"Bad request","type":"Bad Request","data":null}`,
		},
		{
			name:   "malformed route param",
			path:   "/orders/bad",
			status: 400,
			want:   `{"code":400,"message":"Bad request","type":"Bad Request","data":null}`,
		},
		{
			name:   "valid merged request",
			path:   "/orders/3?id=2&source=query",
			body:   `{"id":1,"source":"body","email":"orders@example.com","address":{"postalCode":"12345"},"items":[{"qty":2}]}`,
			status: 200,
			want:   `{"id":3,"source":"query","email":"orders@example.com","address":{"postalCode":"12345"},"items":[{"qty":2}],"labels":null}`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", tt.path, strings.NewReader(tt.body))
			req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tt.status {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.status)
			}
			var got, want any
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tt.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("response = %#v, want %#v", got, want)
			}
		})
	}
}

func TestBindPointerAndMap(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(zap.NewNop())})
	app.Post("/items", func(c fiber.Ctx) error {
		item, err := gorequest.Bind[*lineItem](c)
		if err != nil {
			return err
		}
		return c.JSON(item)
	})
	app.Get("/labels/:name", func(c fiber.Ctx) error {
		labels, err := gorequest.Bind[map[string]string](c)
		if err != nil {
			return err
		}
		return c.JSON(labels)
	})

	req := httptest.NewRequest("POST", "/items", strings.NewReader(`{"qty":-1}`))
	req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 422 {
		t.Errorf("pointer validation status = %d, want 422", resp.StatusCode)
	}

	resp, err = app.Test(httptest.NewRequest("GET", "/labels/route?name=query&label=one", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var labels map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&labels); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || !reflect.DeepEqual(labels, map[string]string{"name": "route", "label": "one"}) {
		t.Errorf("labels = %v (status %d)", labels, resp.StatusCode)
	}
}

type failedLookup struct{}

func (failedLookup) Validate() error {
	return validation.Errors{"field": validation.NewInternalError(errors.New("lookup failed"))}
}

func TestBindInternalValidationFailure(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: goerror.NewErrorHandler(zap.NewNop())})
	app.Post("/", func(c fiber.Ctx) error {
		_, err := gorequest.Bind[failedLookup](c)
		return err
	})
	resp, err := app.Test(httptest.NewRequest("POST", "/", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 500 {
		t.Fatalf("status = %d, want 500", resp.StatusCode)
	}
}
