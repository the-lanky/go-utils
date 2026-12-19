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
	} `mapstructure:"db"`
}

func load() (Config, error) {
	return goconfig.Load[Config](goconfig.WithEnvPrefix("ORDERS"))
}
```

Values come from, lowest priority first:
1. `default:"..."` tags
2. `config.yaml` (`WithFile(path)` reads another file in any format Viper reads)
3. `.env` (`WithDotEnv(path)`)
4. environment variables

The default files are optional. A file named with `WithFile` or `WithDotEnv` must exist, and `""` turns that file off.

Keys come from the `mapstructure` tags. A key's environment variable is its path in upper snake case: `db.sslMode` is `DB_SSL_MODE` and `redis.master_name` is `REDIS_MASTER_NAME`. `env:"NAME"` gives one field its own variable name. Strings convert to durations (`"5s"`), comma-separated slices and the basic types.

Set `ORDERS_DB_HOST` before loading the example configuration, or supply `db.host` in a configuration file.

Fields tagged `required:"true"` that end up empty make `Load` return a `*goconfig.MissingError` listing every one, with their variable names. `MustLoad` stops the program instead. `WithViper(v)` loads through your own Viper instance, and `WithDecodeHook` adds conversions for your own types.
