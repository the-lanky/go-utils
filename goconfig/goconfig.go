// Package goconfig loads a service's configuration into a struct.
//
// Values come from, lowest priority first:
//
//  1. `default:"..."` struct tags
//  2. a config file (config.yaml by default; any format Viper reads)
//  3. a .env file
//  4. environment variables
//
// Keys follow the struct's mapstructure tags. The environment variable for a
// key is its path in upper snake case, with an optional prefix:
// db.sslMode is DB_SSL_MODE, or ORDERS_DB_SSL_MODE with WithEnvPrefix("ORDERS").
// An `env:"NAME"` tag sets the full variable name for one field instead.
//
// goconfig does not import any other package of this module, so it can be
// used on its own, and any of those packages can be used without it.
package goconfig

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
	"unicode"

	"github.com/go-viper/mapstructure/v2"
	"github.com/joho/godotenv"
	"github.com/spf13/viper"
)

const (
	defaultFile   = "config.yaml"
	defaultDotEnv = ".env"
)

type settings struct {
	viper        *viper.Viper
	file         string
	fileRequired bool
	dotEnv       string
	dotRequired  bool
	envPrefix    string
	hooks        []mapstructure.DecodeHookFunc
	lookupEnv    func(string) (string, bool)
}

// Option changes how Load reads configuration.
type Option func(*settings)

// WithFile reads the config file at path instead of config.yaml. The file
// must exist. Pass "" to read no config file.
func WithFile(path string) Option {
	return func(s *settings) {
		s.file = path
		s.fileRequired = path != ""
	}
}

// WithDotEnv reads the .env file at path instead of ./.env. The file must
// exist. Pass "" to read no .env file.
func WithDotEnv(path string) Option {
	return func(s *settings) {
		s.dotEnv = path
		s.dotRequired = path != ""
	}
}

// WithEnvPrefix puts prefix and "_" in front of every environment variable
// name: WithEnvPrefix("ORDERS") reads ORDERS_DB_HOST for db.host.
func WithEnvPrefix(prefix string) Option {
	return func(s *settings) { s.envPrefix = strings.TrimSuffix(strings.ToUpper(prefix), "_") }
}

// WithViper loads through v instead of a new Viper instance, keeping
// whatever v already has (defaults, files, flags you bound). Environment and
// .env values are applied with v.Set, so they take priority over those.
func WithViper(v *viper.Viper) Option {
	return func(s *settings) { s.viper = v }
}

// WithDecodeHook adds decode hooks, for field types the defaults don't
// handle. Strings already convert to durations, comma-separated slices and
// the basic types.
func WithDecodeHook(hooks ...mapstructure.DecodeHookFunc) Option {
	return func(s *settings) { s.hooks = append(s.hooks, hooks...) }
}

// withLookupEnv replaces os.LookupEnv, for tests.
func withLookupEnv(fn func(string) (string, bool)) Option {
	return func(s *settings) { s.lookupEnv = fn }
}

// MissingError lists required fields that ended up empty.
type MissingError struct {
	// Keys are the config keys, such as "db.host".
	Keys []string
	// Env are the matching environment variable names, such as "DB_HOST".
	Env []string
}

func (e *MissingError) Error() string {
	return fmt.Sprintf("goconfig: required values missing: %s (env %s)",
		strings.Join(e.Keys, ", "), strings.Join(e.Env, ", "))
}

// Load reads configuration into a new T. T must be a struct.
//
// A field tagged `required:"true"` that is still empty afterwards makes Load
// return a *MissingError naming every such field.
func Load[T any](opts ...Option) (T, error) {
	var out T
	t := reflect.TypeOf(out)
	if t == nil || t.Kind() != reflect.Struct {
		return out, fmt.Errorf("goconfig: Load needs a struct type, got %v", t)
	}

	s := &settings{
		file:      defaultFile,
		dotEnv:    defaultDotEnv,
		lookupEnv: os.LookupEnv,
	}
	for _, o := range opts {
		o(s)
	}
	v := s.viper
	if v == nil {
		v = viper.New()
	}

	leaves := collectLeaves(t, nil, []int{})

	for _, l := range leaves {
		if l.def != "" {
			v.SetDefault(l.key, l.def)
		}
	}

	if s.file != "" {
		if err := readFile(v, s.file, s.fileRequired); err != nil {
			return out, err
		}
	}

	dot, err := readDotEnv(s.dotEnv, s.dotRequired)
	if err != nil {
		return out, err
	}

	for _, l := range leaves {
		name := l.envName(s.envPrefix)
		if val, ok := s.lookupEnv(name); ok {
			v.Set(l.key, val)
		} else if val, ok := dot[name]; ok {
			v.Set(l.key, val)
		}
	}

	hooks := append([]mapstructure.DecodeHookFunc{
		mapstructure.StringToTimeDurationHookFunc(),
		mapstructure.StringToSliceHookFunc(","),
		mapstructure.TextUnmarshallerHookFunc(),
	}, s.hooks...)
	if err := v.Unmarshal(&out, viper.DecodeHook(mapstructure.ComposeDecodeHookFunc(hooks...))); err != nil {
		return out, fmt.Errorf("goconfig: decode: %w", err)
	}

	if err := checkRequired(reflect.ValueOf(&out).Elem(), leaves, s.envPrefix); err != nil {
		return out, err
	}
	return out, nil
}

// MustLoad is Load that stops the program when loading fails.
func MustLoad[T any](opts ...Option) T {
	out, err := Load[T](opts...)
	if err != nil {
		log.Fatal(err)
	}
	return out
}

func readFile(v *viper.Viper, path string, required bool) error {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) && !required {
			return nil
		}
		return fmt.Errorf("goconfig: config file %s: %w", path, err)
	}
	v.SetConfigFile(path)
	if ext := strings.TrimPrefix(filepath.Ext(path), "."); ext == "yml" {
		v.SetConfigType("yaml")
	}
	if err := v.MergeInConfig(); err != nil {
		return fmt.Errorf("goconfig: read %s: %w", path, err)
	}
	return nil
}

func readDotEnv(path string, required bool) (map[string]string, error) {
	if path == "" {
		return nil, nil
	}
	m, err := godotenv.Read(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && !required {
			return nil, nil
		}
		return nil, fmt.Errorf("goconfig: .env file %s: %w", path, err)
	}
	return m, nil
}

// leaf is one configurable value: a field that isn't a nested struct.
type leaf struct {
	key      string   // Viper key: lowercased path, e.g. "db.sslmode"
	path     []string // the same path with the tag's own casing, for env names
	index    []int    // field index path from the root; nil under a pointer
	def      string
	env      string // explicit env tag
	required bool
}

func (l leaf) envName(prefix string) string {
	if l.env != "" {
		return l.env
	}
	parts := make([]string, len(l.path))
	for i, p := range l.path {
		parts[i] = snakeUpper(p)
	}
	name := strings.Join(parts, "_")
	if prefix != "" {
		name = prefix + "_" + name
	}
	return name
}

var timeType = reflect.TypeOf(time.Time{})

func collectLeaves(t reflect.Type, path []string, index []int) []leaf {
	var out []leaf
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, squash := tagName(f)
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		var idx []int
		if index != nil {
			idx = append(append([]int{}, index...), i)
		}
		ft := f.Type
		if ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.Struct && ft != timeType && !implementsTextUnmarshaler(ft) {
			p := path
			if !squash { // mapstructure nests embedded structs unless tagged ",squash"
				p = append(append([]string{}, path...), name)
			}
			if f.Type.Kind() == reflect.Pointer {
				idx = nil // required checks can't see through a nil pointer
			}
			out = append(out, collectLeaves(ft, p, idx)...)
			continue
		}
		full := append(append([]string{}, path...), name)
		out = append(out, leaf{
			key:      strings.ToLower(strings.Join(full, ".")),
			path:     full,
			index:    idx,
			def:      f.Tag.Get("default"),
			env:      f.Tag.Get("env"),
			required: f.Tag.Get("required") == "true",
		})
	}
	return out
}

func implementsTextUnmarshaler(t reflect.Type) bool {
	tu := reflect.TypeOf((*interface{ UnmarshalText([]byte) error })(nil)).Elem()
	return reflect.PointerTo(t).Implements(tu)
}

func tagName(f reflect.StructField) (name string, squash bool) {
	tag := f.Tag.Get("mapstructure")
	parts := strings.Split(tag, ",")
	for _, p := range parts[1:] {
		if p == "squash" {
			squash = true
		}
	}
	return parts[0], squash
}

func checkRequired(root reflect.Value, leaves []leaf, prefix string) error {
	var miss MissingError
	for _, l := range leaves {
		if !l.required || l.index == nil {
			continue
		}
		fv, ok := fieldByIndex(root, l.index)
		if ok && !fv.IsZero() {
			continue
		}
		miss.Keys = append(miss.Keys, l.key)
		miss.Env = append(miss.Env, l.envName(prefix))
	}
	if len(miss.Keys) > 0 {
		return &miss
	}
	return nil
}

func fieldByIndex(v reflect.Value, index []int) (reflect.Value, bool) {
	for _, i := range index {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return reflect.Value{}, false
			}
			v = v.Elem()
		}
		v = v.Field(i)
	}
	return v, true
}

// snakeUpper turns "sslMode", "ssl_mode" or "SSLMode" into "SSL_MODE".
func snakeUpper(s string) string {
	var b strings.Builder
	r := []rune(s)
	for i, c := range r {
		if unicode.IsUpper(c) && i > 0 && r[i-1] != '_' &&
			(unicode.IsLower(r[i-1]) || (i+1 < len(r) && unicode.IsLower(r[i+1]))) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToUpper(c))
	}
	return b.String()
}
