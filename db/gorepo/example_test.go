package gorepo_test

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"
	"github.com/the-lanky/go-utils/v3/db/gorepo"
	"github.com/the-lanky/go-utils/v3/fiber/goerror"
	"github.com/the-lanky/go-utils/v3/fiber/gorequest"
	"github.com/the-lanky/go-utils/v3/fiber/goresponse"
	"gorm.io/gorm"
)

type Order struct {
	ID        uint
	Name      string
	Active    bool
	DeletedAt gorm.DeletedAt // Delete sets this instead of removing the row
}

// Embed the repository to add your own queries.
type OrderRepo struct {
	*gorepo.Repository[Order]
}

func (r OrderRepo) ByName(ctx context.Context, name string) ([]Order, error) {
	var out []Order
	err := r.DB(ctx).Where("name = ?", name).Find(&out).Error
	return out, err
}

const ErrOrderNotFound goerror.GoFiberErrorCode = 2001

func Example() {
	var db *gorm.DB // pg.Database()
	repo := OrderRepo{gorepo.New[Order](db)}
	res := goresponse.NewGoResponseClient()

	app := fiber.New()
	app.Get("/orders", func(c fiber.Ctx) error {
		page := gorequest.Page(c, gorequest.WithAllowedSort("name", "createdAt"))
		orders, total, err := repo.Paginate(c.Context(), page,
			gorepo.Where("active = ?", true),
			gorepo.OrderBy(page.Sort, map[string]string{"name": "name", "createdAt": "created_at"}),
		)
		if err != nil {
			return err
		}
		return res.Jsonify(c, fiber.StatusOK, "OK", orders,
			res.CreateMeta(page.Page, page.PerPage, int(total)))
	})
	app.Get("/orders/:id", func(c fiber.Ctx) error {
		order, err := repo.Find(c.Context(), c.Params("id"))
		if errors.Is(err, gorepo.ErrNotFound) {
			return goerror.ComposeClientError(ErrOrderNotFound, err) // registered as 404
		}
		if err != nil {
			return err
		}
		return c.JSON(order)
	})
}
