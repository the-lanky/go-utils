package goconfig_test

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/the-lanky/go-utils/v3/goconfig"
)

type Config struct {
	DB struct {
		Host    string        `mapstructure:"host" required:"true"`
		Port    int           `mapstructure:"port" default:"5432"`
		Timeout time.Duration `mapstructure:"timeout" default:"5s"`
		// env sets the full variable name; the prefix is not added.
		Password string `mapstructure:"password" env:"PGPASSWORD"`
	} `mapstructure:"db"`
}

func ExampleLoad() {
	os.Setenv("ORDERS_DB_HOST", "db.internal")
	defer os.Unsetenv("ORDERS_DB_HOST")

	cfg, err := goconfig.Load[Config](
		goconfig.WithEnvPrefix("ORDERS"), // ORDERS_DB_HOST instead of DB_HOST
		goconfig.WithFile(""),            // no config.yaml in this example
		goconfig.WithDotEnv(""),          // no .env either
	)
	if err != nil {
		panic(err)
	}
	fmt.Println(cfg.DB.Host, cfg.DB.Port, cfg.DB.Timeout)
	// Output: db.internal 5432 5s
}

func ExampleMissingError() {
	_, err := goconfig.Load[Config](goconfig.WithFile(""), goconfig.WithDotEnv(""))

	var missing *goconfig.MissingError
	if errors.As(err, &missing) {
		fmt.Println(missing.Keys, missing.Env)
	}
	// Output: [db.host] [DB_HOST]
}
