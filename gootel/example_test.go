package gootel_test

import (
	"context"

	"github.com/the-lanky/go-utils/v3/db/gopostgres"
	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/gohttp"
	"github.com/the-lanky/go-utils/v3/gootel"
	"github.com/the-lanky/go-utils/v3/goredis"
	"go.uber.org/zap"
)

func Example() {
	log := zap.NewNop()

	// The service sets up the OpenTelemetry SDK first (otel.SetTracerProvider,
	// otel.SetMeterProvider, otel.SetTextMapPropagator); gootel uses the
	// global providers.
	app := goapp.New(goapp.Config{Port: 8080}, log,
		goapp.WithMiddleware(gootel.Middleware()...),
	)

	stock, err := gohttp.New(gohttp.Config{BaseURL: "http://stock.internal"}, log)
	if err != nil {
		log.Fatal("gohttp", zap.Error(err))
	}
	stock.HTTP().Transport = gootel.Transport(stock.HTTP().Transport)

	_ = app
}

func ExampleGORM() {
	ctx := context.Background()
	pg, err := gopostgres.Open(ctx, true, gopostgres.GoPostgresConfiguration{URL: "postgres://localhost/app"}, zap.NewNop())
	if err != nil {
		return
	}
	// One span per query; values are left out of db.query.text.
	_ = gootel.GORM(pg.Database())
}

func ExampleRedis() {
	ctx := context.Background()
	rdb, err := goredis.Open(ctx, goredis.GoRedisConfig{URL: "redis://localhost:6379/0"}, zap.NewNop())
	if err != nil {
		return
	}
	// One span per command; arguments are left out.
	_ = gootel.Redis(rdb.Client())
}
