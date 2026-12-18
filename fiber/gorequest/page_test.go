package gorequest_test

import (
	"encoding/json"
	"math"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/fiber/gorequest"
	"github.com/the-lanky/go-utils/v3/fiber/goresponse"
)

func TestPage(t *testing.T) {
	for _, tt := range []struct {
		name  string
		query string
		opts  []gorequest.Option
		want  gorequest.PageQuery
	}{
		{"defaults", "", nil, gorequest.PageQuery{Page: 1, PerPage: 10}},
		{"invalid values", "?page=0&perPage=bad", nil, gorequest.PageQuery{Page: 1, PerPage: 10}},
		{"cap", "?page=3&perPage=200", nil, gorequest.PageQuery{Page: 3, PerPage: 100, Offset: 200}},
		{"cap disabled", "?page=3&perPage=200", []gorequest.Option{gorequest.WithMaxPerPage(0)}, gorequest.PageQuery{Page: 3, PerPage: 200, Offset: 400}},
		{"custom default", "?page=3", []gorequest.Option{gorequest.WithDefaultPerPage(20)}, gorequest.PageQuery{Page: 3, PerPage: 20, Offset: 40}},
		{"large offset", "?page=" + strconv.Itoa(math.MaxInt), nil, gorequest.PageQuery{Page: math.MaxInt, PerPage: 10, Offset: math.MaxInt}},
		{
			name:  "sort order and allowlist",
			query: "?sort=-createdAt,unknown,name,CreatedAt,-,",
			opts:  []gorequest.Option{gorequest.WithAllowedSort("name", "createdAt")},
			want: gorequest.PageQuery{
				Page: 1, PerPage: 10,
				Sort: []gorequest.SortField{{Field: "createdAt", Desc: true}, {Field: "name"}},
			},
		},
		{"sorting disabled", "?sort=name", []gorequest.Option{gorequest.WithAllowedSort()}, gorequest.PageQuery{Page: 1, PerPage: 10}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app := fiber.New()
			res := goresponse.NewGoResponseClient()
			app.Get("/", func(c fiber.Ctx) error {
				page := gorequest.Page(c, tt.opts...)
				return res.Jsonify(c, fiber.StatusOK, "OK", page, res.CreateMeta(page.Page, page.PerPage, 200))
			})
			resp, err := app.Test(httptest.NewRequest("GET", "/"+tt.query, nil))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var got struct {
				Data gorequest.PageQuery
				Meta goresponse.HttpMetaResponse
			}
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Data, tt.want) {
				t.Errorf("page = %+v, want %+v", got.Data, tt.want)
			}
			if got.Meta.Page != tt.want.Page || got.Meta.PerPage != tt.want.PerPage || got.Meta.Total != 200 {
				t.Errorf("metadata = %+v", got.Meta)
			}
		})
	}
}
