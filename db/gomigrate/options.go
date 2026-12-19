package gomigrate

import (
	"errors"
	"io/fs"
	"math"
	"regexp"
	"time"
)

type options struct {
	dir, seedDir     string
	table, seedTable string
	seedEnv          string
	lockTimeout      time.Duration
}

// Option configures a Migrator.
type Option func(*options)

// WithDir sets the relative migration directory. The default is migrations.
func WithDir(dir string) Option { return func(o *options) { o.dir = dir } }

// WithSeedDir sets the relative parent directory for seeds. The default is seeds.
func WithSeedDir(dir string) Option { return func(o *options) { o.seedDir = dir } }

// WithTable sets the migration version table in the current Postgres schema.
func WithTable(table string) Option { return func(o *options) { o.table = table } }

// WithSeedTable sets the seed version table. The default is schema_seeds.
func WithSeedTable(table string) Option { return func(o *options) { o.seedTable = table } }

// WithSeedEnv configures the default seed environment, including for CLI commands.
func WithSeedEnv(env string) Option { return func(o *options) { o.seedEnv = env } }

// WithLockTimeout bounds PostgreSQL lock waits on the migration connection.
func WithLockTimeout(timeout time.Duration) Option {
	return func(o *options) { o.lockTimeout = timeout }
}

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

func (o options) validate() error {
	if !fs.ValidPath(o.dir) || !fs.ValidPath(o.seedDir) {
		return errors.New("gomigrate: directories must be relative filesystem paths")
	}
	if !namePattern.MatchString(o.table) || !namePattern.MatchString(o.seedTable) ||
		len(o.table) > 63 || len(o.seedTable) > 63 || o.table == o.seedTable {
		return errors.New("gomigrate: migration and seed tables must be distinct valid identifiers")
	}
	if o.seedEnv != "" && !namePattern.MatchString(o.seedEnv) {
		return errors.New("gomigrate: invalid seed environment")
	}
	if o.lockTimeout <= 0 || o.lockTimeout > math.MaxInt32*time.Millisecond {
		return errors.New("gomigrate: lock timeout is outside the Postgres range")
	}
	return nil
}
