# goconfig

Load typed service configuration from defaults, YAML, dotenv files, and environment variables.

`github.com/the-lanky/go-utils/v3/goconfig`

```go
package example

import (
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

func load() (Config, error) {
	return goconfig.Load[Config](goconfig.WithEnvPrefix("ORDERS")) // ORDERS_DB_HOST instead of DB_HOST
}
```

## Sources

Values come from, lowest priority first:
1. `default:"..."` tags
2. `config.yaml` (`WithFile(path)` reads another file in any format Viper reads)
3. `.env` (`WithDotEnv(path)`)
4. environment variables

The default files are optional. A file named with `WithFile` or `WithDotEnv`
must exist, and `""` turns that file off.

## Keys and environment variables

Keys come from the `mapstructure` tags. A key's environment variable is its
path in upper snake case: `db.sslMode` is `DB_SSL_MODE` and
`redis.master_name` is `REDIS_MASTER_NAME`. `WithEnvPrefix("ORDERS")` adds
`ORDERS_` to every derived name (`ORDERS_DB_HOST`). `env:"NAME"` gives one
field its exact variable name, without the prefix.

Strings convert to durations (`"5s"`), comma-separated slices and the basic
types. `WithDecodeHook` adds conversions for your own types.

## Required fields

Fields tagged `required:"true"` that end up empty make `Load` return a
`*goconfig.MissingError` that lists every one, so a misconfigured deploy
reports all its problems at once. `MustLoad` stops the program instead.

```go
package example

import (
	"errors"
	"fmt"

	"github.com/the-lanky/go-utils/v3/goconfig"
)

type Config struct {
	DB struct {
		Host string `mapstructure:"host" required:"true"`
	} `mapstructure:"db"`
}

func check() {
	_, err := goconfig.Load[Config]()
	var missing *goconfig.MissingError
	if errors.As(err, &missing) {
		fmt.Println(missing.Keys, missing.Env) // [db.host] [DB_HOST]
	}
}
```

## Options

| Option | Effect |
|---|---|
| `WithEnvPrefix(p)` | prefix every derived environment variable name |
| `WithFile(path)` | read this config file instead of `config.yaml`; `""` turns it off |
| `WithDotEnv(path)` | read this dotenv file instead of `.env`; `""` turns it off |
| `WithViper(v)` | load through your own Viper instance |
| `WithDecodeHook(h...)` | add mapstructure decode hooks |

goconfig is optional: every config struct in this module also loads from
Viper directly, and zero values get the package defaults.
