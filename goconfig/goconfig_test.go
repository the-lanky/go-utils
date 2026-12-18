package goconfig

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/spf13/viper"
)

type dbConf struct {
	Host           string        `mapstructure:"host" required:"true"`
	Port           int           `mapstructure:"port" default:"5432"`
	SSLMode        string        `mapstructure:"sslMode" default:"disable"`
	ConnectTimeout time.Duration `mapstructure:"connectTimeout" default:"5s"`
}

type redisConf struct {
	Addrs      []string `mapstructure:"addresses"`
	MasterName string   `mapstructure:"master_name"`
}

type Common struct {
	Region string `mapstructure:"region" default:"ap-southeast-1"`
}

type testConf struct {
	Common `mapstructure:",squash"`
	Name   string    `mapstructure:"name" default:"svc"`
	Debug  bool      `mapstructure:"debug"`
	Token  string    `env:"API_TOKEN"`
	DB     dbConf    `mapstructure:"db"`
	Redis  redisConf `mapstructure:"redis"`
	Skip   string    `mapstructure:"-"`
}

func env(m map[string]string) Option {
	return withLookupEnv(func(k string) (string, bool) { v, ok := m[k]; return v, ok })
}

func write(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPriority(t *testing.T) {
	dir := t.TempDir()
	yaml := write(t, dir, "config.yaml", `
name: from-yaml
debug: true
db:
  host: yaml-host
  port: 6000
  sslMode: require
redis:
  addresses: [a:1, b:2]
`)
	dot := write(t, dir, ".env", "DB_HOST=dotenv-host\nDB_PORT=7000\n")

	c, err := Load[testConf](WithFile(yaml), WithDotEnv(dot), env(map[string]string{
		"DB_HOST":           "env-host",
		"REDIS_MASTER_NAME": "mymaster",
		"API_TOKEN":         "tok",
	}))
	if err != nil {
		t.Fatal(err)
	}

	checks := map[string][2]any{
		"default":           {c.DB.ConnectTimeout, 5 * time.Second},
		"squashed default":  {c.Region, "ap-southeast-1"},
		"yaml over default": {c.Name, "from-yaml"},
		"yaml camelCase":    {c.DB.SSLMode, "require"},
		"yaml bool":         {c.Debug, true},
		".env over yaml":    {c.DB.Port, 7000},
		"env over .env":     {c.DB.Host, "env-host"},
		"env snake tag":     {c.Redis.MasterName, "mymaster"},
		"env tag":           {c.Token, "tok"},
		"yaml slice":        {c.Redis.Addrs, []string{"a:1", "b:2"}},
	}
	for name, ch := range checks {
		if !reflect.DeepEqual(ch[0], ch[1]) {
			t.Errorf("%s: got %v, want %v", name, ch[0], ch[1])
		}
	}
}

func TestEnvNamesAndPrefix(t *testing.T) {
	c, err := Load[testConf](WithFile(""), WithDotEnv(""), WithEnvPrefix("orders_"), env(map[string]string{
		"ORDERS_DB_HOST":            "h",
		"ORDERS_DB_SSL_MODE":        "verify-full",
		"ORDERS_DB_CONNECT_TIMEOUT": "250ms",
		"ORDERS_REDIS_ADDRESSES":    "x:1,y:2",
		"ORDERS_DEBUG":              "true",
		"DB_PORT":                   "1", // no prefix: ignored
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.DB.SSLMode != "verify-full" || c.DB.ConnectTimeout != 250*time.Millisecond || !c.Debug {
		t.Errorf("env not applied: %+v", c)
	}
	if !reflect.DeepEqual(c.Redis.Addrs, []string{"x:1", "y:2"}) {
		t.Errorf("slice from env = %v", c.Redis.Addrs)
	}
	if c.DB.Port != 5432 {
		t.Errorf("unprefixed var used: port %d", c.DB.Port)
	}
}

func TestRequired(t *testing.T) {
	_, err := Load[testConf](WithFile(""), WithDotEnv(""), env(nil))
	var miss *MissingError
	if !errors.As(err, &miss) {
		t.Fatalf("want MissingError, got %v", err)
	}
	if !reflect.DeepEqual(miss.Keys, []string{"db.host"}) || !reflect.DeepEqual(miss.Env, []string{"DB_HOST"}) {
		t.Errorf("missing = %+v", miss)
	}
}

func TestFiles(t *testing.T) {
	t.Run("default files are optional", func(t *testing.T) {
		t.Chdir(t.TempDir())
		if _, err := Load[testConf](env(map[string]string{"DB_HOST": "h"})); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("default files are read from the working directory", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		write(t, dir, "config.yaml", "name: cwd\n")
		write(t, dir, ".env", "DB_HOST=cwd-host\n")
		c, err := Load[testConf](env(nil))
		if err != nil {
			t.Fatal(err)
		}
		if c.Name != "cwd" || c.DB.Host != "cwd-host" {
			t.Errorf("got %+v", c)
		}
	})
	t.Run("explicit files must exist", func(t *testing.T) {
		if _, err := Load[testConf](WithFile("/nope/config.yaml")); err == nil {
			t.Error("missing config file: want error")
		}
		if _, err := Load[testConf](WithFile(""), WithDotEnv("/nope/.env")); err == nil {
			t.Error("missing .env: want error")
		}
	})
}

func TestWithViper(t *testing.T) {
	v := viper.New()
	v.Set("name", "from-viper")
	c, err := Load[testConf](WithViper(v), WithFile(""), WithDotEnv(""), env(map[string]string{"DB_HOST": "h"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "from-viper" {
		t.Errorf("name = %q", c.Name)
	}
}

func TestNotStruct(t *testing.T) {
	if _, err := Load[map[string]any](); err == nil {
		t.Error("want error for non-struct type")
	}
}

func TestSnakeUpper(t *testing.T) {
	for in, want := range map[string]string{
		"sslMode": "SSL_MODE", "master_name": "MASTER_NAME", "SSLMode": "SSL_MODE",
		"host": "HOST", "maximumIdleConnection": "MAXIMUM_IDLE_CONNECTION", "Name": "NAME",
	} {
		if got := snakeUpper(in); got != want {
			t.Errorf("snakeUpper(%q) = %q, want %q", in, got, want)
		}
	}
}
