package gopostgres_test

import (
	"context"
	"database/sql"
	"time"

	"github.com/the-lanky/go-utils/v3/db/gopostgres"
	"gorm.io/gorm"
)

func ExampleOpen() {
	ctx := context.Background()
	pg, err := gopostgres.Open(ctx, false, gopostgres.GoPostgresConfiguration{
		URL: "postgres://orders:secret@localhost:5432/orders", ApplicationName: "orders-api",
		ConnectTimeout: 5 * time.Second, Retries: 5, RetryInterval: 3 * time.Second,
	}, nil)
	if err != nil {
		panic(err)
	}
	defer pg.Close()

	_ = pg.Database() // *gorm.DB
	_ = pg.SQL()      // *sql.DB
}

type Order struct {
	ID uint
}

type OrderRepo struct{ db *gorm.DB }

// Create joins the transaction in ctx, if there is one.
func (r *OrderRepo) Create(ctx context.Context, o *Order) error {
	return gopostgres.Conn(ctx, r.db).Create(o).Error
}

func ExampleNewGoPostgresTransaction() {
	var db *gorm.DB // pg.Database()
	var reserveStock func(context.Context) error
	ctx := context.Background()

	orders := &OrderRepo{db: db}
	tr := gopostgres.NewGoPostgresTransaction(db)
	err := tr.Run(ctx, func(ctx context.Context) error {
		if err := orders.Create(ctx, &Order{}); err != nil {
			return err // rolls back
		}
		return reserveStock(ctx)
	}, &sql.TxOptions{Isolation: sql.LevelSerializable})
	_ = err
}

func ExampleRegister() {
	var reporting gopostgres.GoPostgres // from gopostgres.Open
	gopostgres.Register("reporting", reporting.Database())

	db, err := gopostgres.Connection("reporting")
	_, _ = db, err
	tr, err := gopostgres.Transaction("reporting")
	_, _ = tr, err
}
