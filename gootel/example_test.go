package gootel_test

import (
	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/gohttp"
	"github.com/the-lanky/go-utils/v3/gootel"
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
