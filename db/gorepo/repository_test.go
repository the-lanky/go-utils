package gorepo_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/the-lanky/go-utils/v3/db/gopostgres"
	"github.com/the-lanky/go-utils/v3/db/gorepo"
	"github.com/the-lanky/go-utils/v3/fiber/gorequest"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

type order struct {
	ID     uint
	Name   string
	Active bool
	Lines  []orderLine `gorm:"constraint:OnDelete:CASCADE"`
}

type orderLine struct {
	ID      uint
	OrderID uint
	SKU     string
}

func TestOrderByUsesOnlyMappedColumns(t *testing.T) {
	db, err := gorm.Open(postgres.Open("postgres://localhost/test"), &gorm.Config{DisableAutomaticPing: true, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	sql := db.ToSQL(func(db *gorm.DB) *gorm.DB {
		return db.Scopes(gorepo.OrderBy([]gorequest.SortField{
			{Field: "name", Desc: true}, {Field: "other"},
		}, map[string]string{"name": "name"})).Find(&[]order{})
	})
	if !strings.Contains(sql, `ORDER BY "orders"."name" DESC`) || strings.Contains(sql, "other") {
		t.Fatalf("unexpected sort SQL %s", sql)
	}
}

func TestInvalidPage(t *testing.T) {
	repo := gorepo.New[order](nil)
	if _, _, err := repo.Paginate(context.Background(), gorequest.PageQuery{}); err == nil {
		t.Fatal("zero page size should return an error")
	}
}

func TestIntegrationRepository(t *testing.T) {
	dsn := os.Getenv("GOPOSTGRES_TEST_URL")
	if dsn == "" {
		t.Skip("GOPOSTGRES_TEST_URL not set")
	}
	ctx := context.Background()
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		NamingStrategy: schema.NamingStrategy{TablePrefix: fmt.Sprintf("gorepo_%d_", time.Now().UnixNano())},
	})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	check(t, err)
	t.Cleanup(func() {
		if err := db.Migrator().DropTable(&orderLine{}, &order{}); err != nil {
			t.Error(err)
		}
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
	})
	check(t, db.AutoMigrate(&order{}, &orderLine{}))
	repo := gorepo.New[order](db)

	for _, name := range []string{"Alice", "Bob", "Carol"} {
		check(t, repo.Create(ctx, &order{Name: name, Active: true, Lines: []orderLine{{SKU: "item"}}}))
	}
	check(t, repo.Create(ctx, &order{Name: "Inactive"}))
	first, err := repo.First(ctx, gorepo.Where("active = ?", true))
	check(t, err)
	if first.Name != "Alice" {
		t.Fatalf("first = %+v", first)
	}
	found, err := repo.Find(ctx, first.ID, gorepo.Preload("Lines"))
	check(t, err)
	if len(found.Lines) != 1 || found.Lines[0].SKU != "item" {
		t.Fatalf("preloaded order = %+v", found)
	}
	page := gorequest.PageQuery{PerPage: 1, Offset: 1, Sort: []gorequest.SortField{{Field: "name", Desc: true}}}
	rows, total, err := repo.Paginate(ctx, page, gorepo.Where("active = ?", true),
		gorepo.OrderBy(page.Sort, map[string]string{"name": "name"}), gorepo.Preload("Lines"))
	check(t, err)
	if len(rows) != 1 || rows[0].Name != "Bob" || len(rows[0].Lines) != 1 || total != 3 {
		t.Fatalf("page = %+v, total = %d", rows, total)
	}

	check(t, repo.Update(ctx, &order{ID: first.ID, Name: "Alicia"}))
	check(t, repo.Updates(ctx, first.ID, map[string]any{"active": false}))
	found, err = repo.Find(ctx, first.ID)
	check(t, err)
	if found.Name != "Alicia" || found.Active {
		t.Fatalf("updated order = %+v", found)
	}
	if err := repo.Update(ctx, &order{Name: "missing key"}); !errors.Is(err, gorm.ErrMissingWhereClause) {
		t.Fatalf("missing ID update = %v", err)
	}
	if err := repo.Update(ctx, &order{ID: first.ID + 1000, Name: "missing"}); !errors.Is(err, gorepo.ErrNotFound) {
		t.Fatalf("unknown ID update = %v", err)
	}

	tr := gopostgres.NewGoPostgresTransaction(db)
	rollback := errors.New("rollback")
	err = tr.Run(ctx, func(ctx context.Context) error {
		if err := repo.Create(ctx, &order{Name: "Rolled back"}); err != nil {
			return err
		}
		orders, err := repo.List(ctx, gorepo.Where("name = ?", "Rolled back"))
		if err != nil {
			return err
		}
		if len(orders) != 1 {
			return fmt.Errorf("inside transaction got %v", orders)
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("transaction error = %v", err)
	}
	check(t, repo.Delete(ctx, first.ID))
	exists, err := repo.Exists(ctx, first.ID)
	check(t, err)
	if exists {
		t.Fatal("deleted order still exists")
	}
	if _, err := repo.Find(ctx, first.ID); !errors.Is(err, gorepo.ErrNotFound) || !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing row error = %v", err)
	}
	total, err = repo.Count(ctx, gorepo.Where("active = ?", true))
	check(t, err)
	if total != 2 {
		t.Fatalf("active total = %d", total)
	}
	remaining, err := repo.List(ctx, gorepo.OrderBy([]gorequest.SortField{{Field: "name"}}, map[string]string{"name": "name"}))
	check(t, err)
	var names []string
	for _, row := range remaining {
		names = append(names, row.Name)
	}
	if !reflect.DeepEqual(names, []string{"Bob", "Carol", "Inactive"}) {
		t.Fatalf("remaining orders = %v", names)
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
