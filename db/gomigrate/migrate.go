// Package gomigrate runs embedded Postgres migrations and environment-specific seeds.
package gomigrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/source"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
)

// Migrator uses a pgx-backed SQL pool and a filesystem of SQL migrations.
// The caller owns both the pool and the filesystem.
type Migrator struct {
	db   *sql.DB
	fs   fs.FS
	log  *zap.Logger
	opts options
}

// Status describes the tracked database version. Version is -1 before the first migration.
type Status struct {
	Version int
	Dirty   bool
}

// DirtyError means a prior migration failed and the version needs manual repair.
type DirtyError struct {
	Version int
}

func (e *DirtyError) Error() string {
	return fmt.Sprintf("gomigrate: dirty version %d: repair the database and run migrate force <version>", e.Version)
}

// Unwrap preserves compatibility with golang-migrate's dirty error.
func (e *DirtyError) Unwrap() error { return migrate.ErrDirty{Version: e.Version} }

// New configures a migrator for a pgx-backed pool such as pg.SQL().
// It validates the embedded migration directory without connecting to Postgres.
func New(db *sql.DB, files fs.FS, log *zap.Logger, opts ...Option) (*Migrator, error) {
	if db == nil || files == nil {
		return nil, errors.New("gomigrate: a SQL pool and migration filesystem are required")
	}
	cfg := options{
		dir: "migrations", seedDir: "seeds",
		table: "schema_migrations", seedTable: "schema_seeds",
		lockTimeout: migrate.DefaultLockTimeout,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if log == nil {
		log = gologger.NewLogger(gologger.SetServiceName("GoMigrate"))
	}
	m := &Migrator{db: db, fs: files, log: log.Named("GoMigrate"), opts: cfg}
	if _, err := m.source(cfg.dir); err != nil {
		return nil, err
	}
	return m, nil
}

// Up applies pending migrations. It succeeds if there are none.
func (m *Migrator) Up(ctx context.Context) error {
	return m.change(ctx, m.opts.dir, m.opts.table, applyUp)
}

// Steps applies n migrations, or reverts -n when n is negative.
func (m *Migrator) Steps(ctx context.Context, n int) error {
	if n == 0 {
		return nil
	}
	if n == math.MinInt {
		return errors.New("gomigrate: step count is out of range")
	}
	return m.change(ctx, m.opts.dir, m.opts.table, func(engine *migrate.Migrate) error {
		return engine.Steps(n)
	})
}

// Down reverts only the latest migration.
func (m *Migrator) Down(ctx context.Context) error {
	return m.Steps(ctx, -1)
}

// To migrates up or down to a specific version.
func (m *Migrator) To(ctx context.Context, version uint) error {
	if version > math.MaxInt {
		return errors.New("gomigrate: migration version is out of range")
	}
	return m.change(ctx, m.opts.dir, m.opts.table, func(engine *migrate.Migrate) error {
		return engine.Migrate(version)
	})
}

// Status retrieves the current version and dirty flag.
func (m *Migrator) Status(ctx context.Context) (Status, error) {
	return m.status(ctx, m.opts.dir, m.opts.table)
}

// Version retrieves the current migration version, or -1 before the first migration.
func (m *Migrator) Version(ctx context.Context) (int, error) {
	status, err := m.Status(ctx)
	return status.Version, err
}

// Force updates the recorded version and clears the dirty flag without running SQL files.
// Use -1 for a database with no applied migrations.
func (m *Migrator) Force(ctx context.Context, version int) error {
	if version < -1 {
		return errors.New("gomigrate: force version must be -1 or greater")
	}
	return m.change(ctx, m.opts.dir, m.opts.table, func(engine *migrate.Migrate) error {
		return engine.Force(version)
	})
}

// Seed applies pending seeds for env, using a version table separate from migrations.
func (m *Migrator) Seed(ctx context.Context, env ...string) error {
	dir, err := m.seedPath(env)
	if err != nil {
		return err
	}
	return m.change(ctx, dir, m.opts.seedTable, applyUp)
}

// SeedStatus retrieves the tracked seed version and dirty flag for env.
func (m *Migrator) SeedStatus(ctx context.Context, env ...string) (Status, error) {
	dir, err := m.seedPath(env)
	if err != nil {
		return Status{}, err
	}
	return m.status(ctx, dir, m.opts.seedTable)
}

func (m *Migrator) seedPath(envs []string) (string, error) {
	if len(envs) > 1 {
		return "", errors.New("gomigrate: expected one seed environment")
	}
	env := m.opts.seedEnv
	if len(envs) == 1 {
		env = envs[0]
	}
	if !namePattern.MatchString(env) {
		return "", errors.New("gomigrate: a seed environment containing only letters, digits, hyphens or underscores is required")
	}
	return path.Join(m.opts.seedDir, env), nil
}

func (m *Migrator) source(dir string) (source.Driver, error) {
	// iofs closes filesystems implementing io.Closer. The caller owns this one.
	return iofs.New(struct{ fs.FS }{m.fs}, dir)
}

func (m *Migrator) status(ctx context.Context, dir, table string) (status Status, err error) {
	err = m.run(ctx, dir, table, func(_ *migrate.Migrate, driver database.Driver) error {
		var err error
		status.Version, status.Dirty, err = driver.Version()
		return err
	})
	return status, err
}

func (m *Migrator) change(ctx context.Context, dir, table string, fn func(*migrate.Migrate) error) error {
	return m.run(ctx, dir, table, func(engine *migrate.Migrate, _ database.Driver) error {
		return fn(engine)
	})
}

func (m *Migrator) run(ctx context.Context, dir, table string, fn func(*migrate.Migrate, database.Driver) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	src, err := m.source(dir)
	if err != nil {
		return err
	}
	driver, timeout, err := m.openDriver(ctx, table)
	if err != nil {
		return mapMigrationError(err)
	}
	engine, err := migrate.NewWithInstance("iofs", src, "pgx5", driver)
	if err != nil {
		return errors.Join(err, driver.Close())
	}
	defer func() {
		sourceErr, driverErr := engine.Close()
		if sourceErr != nil || driverErr != nil {
			err = errors.Join(err, sourceErr, driverErr)
		}
	}()

	// PostgreSQL bounds lock acquisition. Give the server time to return
	// before golang-migrate's separate timer can abandon a lock request.
	engine.LockTimeout = timeout + time.Second
	engine.Log = migrationLogger{gologger.FromContext(ctx, m.log).With(zap.String("table", table))}
	stop := context.AfterFunc(ctx, func() { engine.GracefulStop <- true })
	defer stop()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := mapMigrationError(fn(engine, driver)); err != nil {
		return err
	}
	return ctx.Err()
}

func applyUp(engine *migrate.Migrate) error {
	err := engine.Up()
	var pathErr *fs.PathError
	if errors.Is(err, fs.ErrNotExist) && errors.As(err, &pathErr) && pathErr.Op == "first" {
		return nil
	}
	return err
}

type migrationLogger struct{ log *zap.Logger }

func (l migrationLogger) Printf(format string, args ...any) {
	l.log.Info("migration", zap.String("detail", fmt.Sprintf(format, args...)))
}

func (migrationLogger) Verbose() bool { return false }
