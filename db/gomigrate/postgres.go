package gomigrate

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database"
	migratepgx "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

func (m *Migrator) openDriver(ctx context.Context, table string) (database.Driver, time.Duration, error) {
	cfg, err := m.connectionConfig(ctx)
	if err != nil {
		return nil, 0, err
	}
	timeout := m.opts.lockTimeout
	if deadline, ok := ctx.Deadline(); ok {
		timeout = min(timeout, time.Until(deadline))
	}
	if timeout <= 0 {
		return nil, 0, context.DeadlineExceeded
	}
	cfg.RuntimeParams["lock_timeout"] = strconv.FormatInt(max(1, timeout.Milliseconds()), 10)
	if cfg.ConnectTimeout <= 0 || cfg.ConnectTimeout > timeout {
		cfg.ConnectTimeout = timeout
	}

	// The migrate driver owns the pool passed to WithInstance and pins a
	// session for advisory locks. Use a private pool with the same pgx config.
	var physical *pgx.Conn
	pool := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(_ context.Context, conn *pgx.Conn) error {
		physical = conn
		return nil
	}))
	pool.SetMaxOpenConns(1)
	driver, err := migratepgx.WithInstance(pool, &migratepgx.Config{MigrationsTable: table})
	if err != nil {
		// WithInstance can fail after pinning a sql.Conn it does not return.
		if physical != nil {
			closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err = errors.Join(err, physical.Close(closeCtx))
		}
		return nil, 0, errors.Join(err, pool.Close())
	}
	return driver, timeout, nil
}

func (m *Migrator) connectionConfig(ctx context.Context) (*pgx.ConnConfig, error) {
	conn, err := m.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	var cfg *pgx.ConnConfig
	err = conn.Raw(func(raw any) error {
		pgxConn, ok := raw.(*stdlib.Conn)
		if !ok {
			return fmt.Errorf("gomigrate: expected a pgx v5 SQL connection, got %T", raw)
		}
		cfg = pgxConn.Conn().Config()
		return nil
	})
	return cfg, err
}

func mapMigrationError(err error) error {
	if err == nil || err == migrate.ErrNoChange {
		return nil
	}
	var dirty migrate.ErrDirty
	if errors.As(err, &dirty) {
		return &DirtyError{Version: dirty.Version}
	}
	var databaseErr *database.Error
	var pgErr *pgconn.PgError
	if errors.As(err, &databaseErr) && databaseErr.Err == "try lock failed" &&
		errors.As(databaseErr.OrigErr, &pgErr) && pgErr.Code == "55P03" {
		return fmt.Errorf("%w: %v", migrate.ErrLockTimeout, err)
	}
	return err
}
