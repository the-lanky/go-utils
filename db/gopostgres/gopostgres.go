package gopostgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/the-lanky/go-utils/v2/gologger"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/sirupsen/logrus"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	grmlog "gorm.io/gorm/logger"
)

// GoPostgres is an open connection pool.
type GoPostgres interface {
	// Database returns the GORM handle. Use Conn(ctx, db) in repositories
	// so they join a transaction started with Run.
	Database() *gorm.DB
	// SQL returns the underlying *sql.DB.
	SQL() *sql.DB
	// Ping checks the database is reachable, for health and readiness checks.
	Ping(ctx context.Context) error
	Close()
}

type GoPostgresConfiguration struct {
	// URL, when set, is used instead of the individual fields. It may be a
	// postgres:// URL or a "key=value" connection string.
	URL                   string        `mapstructure:"url"`
	Host                  string        `mapstructure:"host"`
	Port                  string        `mapstructure:"port"`
	User                  string        `mapstructure:"user"`
	Password              string        `mapstructure:"password"`
	Database              string        `mapstructure:"database"`
	SSLMode               string        `mapstructure:"sslMode"`
	ApplicationName       string        `mapstructure:"applicationName"`
	ConnectTimeout        time.Duration `mapstructure:"connectTimeout"`
	MaximumIdleConnection int           `mapstructure:"maximumIdleConnection"`
	MaximumOpenConnection int           `mapstructure:"maximumOpenConnection"`
	ConnectionMaxLifeTime time.Duration `mapstructure:"connectionMaxLifeTime"`
	ConnectionMaxIdleTime time.Duration `mapstructure:"connectionMaxIdleTime"`
	SlowSqlThreshold      time.Duration `mapstructure:"slowSqlThreshold"`
	EnableQueryLogging    bool          `mapstructure:"enableQueryLogging"`
	Retries               int           `mapstructure:"retries"`
	RetryInterval         time.Duration `mapstructure:"retryInterval"`
}

// Option customises Open.
type Option func(*options)

type options struct {
	gormConfig *gorm.Config
}

// WithGormConfig sets the GORM configuration (naming strategy, PrepareStmt,
// SkipDefaultTransaction, ...). If it has no Logger, gopostgres sets one.
func WithGormConfig(c *gorm.Config) Option {
	return func(o *options) { o.gormConfig = c }
}

const (
	defaultMaxIdle       = 10
	defaultMaxOpen       = 100
	defaultMaxLifetime   = time.Hour
	defaultSlowThreshold = 2 * time.Second
	defaultRetryInterval = 5 * time.Second
)

type postgre struct {
	db  *gorm.DB
	sql *sql.DB
	log *logrus.Logger
}

// New opens the database like Open and stops the program if it can't connect.
func New(
	isProduction bool,
	config GoPostgresConfiguration,
	log *logrus.Logger,
) GoPostgres {
	if log == nil {
		log = defaultLogger(isProduction)
	}
	pg, err := Open(context.Background(), isProduction, config, log)
	if err != nil {
		log.Fatalf("[GoPostgres] %v", err)
	}
	return pg
}

// Open connects to Postgres, retrying config.Retries times (default 1)
// config.RetryInterval apart (default 5s), and returns an error instead of
// stopping the program. Cancelling ctx stops the retries.
func Open(
	ctx context.Context,
	isProduction bool,
	config GoPostgresConfiguration,
	log *logrus.Logger,
	opts ...Option,
) (GoPostgres, error) {
	if log == nil {
		log = defaultLogger(isProduction)
	}
	var o options
	for _, opt := range opts {
		opt(&o)
	}

	dsn, err := buildDSN(config)
	if err != nil {
		return nil, err
	}
	target := describeTarget(dsn)

	gormConfig := &gorm.Config{}
	if o.gormConfig != nil {
		c := *o.gormConfig
		gormConfig = &c
	}
	if gormConfig.Logger == nil {
		gormConfig.Logger = newGormLogger(isProduction, config, log)
	}
	// Ping ourselves, with ctx, so a cancelled ctx stops a hanging connect.
	gormConfig.DisableAutomaticPing = true

	retries := max(config.Retries, 1)
	interval := defaultRetryInterval
	if config.RetryInterval > 0 {
		interval = config.RetryInterval
	}

	log.Infof("[GoPostgres] Connecting to %s...", target)

	var db *gorm.DB
	var sqlDB *sql.DB
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("gopostgres: connect to %s: %w", target, err)
		}

		db, sqlDB, err = connect(ctx, dsn, gormConfig)
		if err == nil {
			break
		}
		if attempt >= retries {
			return nil, fmt.Errorf("gopostgres: connect to %s failed after %d attempt(s): %w", target, attempt, err)
		}
		log.Warnf("[GoPostgres] Attempt %d/%d failed: %v; retrying in %s", attempt, retries, err, interval)

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("gopostgres: connect to %s: %w (last error: %v)", target, ctx.Err(), err)
		case <-timer.C:
		}
	}

	sqlDB.SetMaxIdleConns(orDefault(config.MaximumIdleConnection, defaultMaxIdle))
	sqlDB.SetMaxOpenConns(orDefault(config.MaximumOpenConnection, defaultMaxOpen))
	sqlDB.SetConnMaxLifetime(orDefault(config.ConnectionMaxLifeTime, defaultMaxLifetime))
	if config.ConnectionMaxIdleTime > 0 {
		sqlDB.SetConnMaxIdleTime(config.ConnectionMaxIdleTime)
	}

	log.Infof("[GoPostgres] Connected to %s", target)
	return &postgre{db: db, sql: sqlDB, log: log}, nil
}

func connect(ctx context.Context, dsn string, cfg *gorm.Config) (*gorm.DB, *sql.DB, error) {
	db, err := gorm.Open(postgres.Open(dsn), cfg)
	if err != nil {
		return nil, nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, nil, err
	}
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, nil, err
	}
	return db, sqlDB, nil
}

func (p *postgre) Database() *gorm.DB {
	return p.db
}

func (p *postgre) SQL() *sql.DB {
	return p.sql
}

func (p *postgre) Ping(ctx context.Context) error {
	if p == nil || p.sql == nil {
		return errors.New("gopostgres: not connected")
	}
	return p.sql.PingContext(ctx)
}

func (p *postgre) Close() {
	if sql := p.sql; sql != nil {
		if err := sql.Close(); err != nil {
			p.log.Errorf("[GoPostgres] Error closing database connection: %v", err)
		} else {
			p.log.Info("[GoPostgres] Database connection closed successfully")
		}
	}
}

// buildDSN returns config.URL with the extra settings added, or a
// postgres:// URL built from the individual fields. Building a URL escapes
// special characters in the user name, password and database name.
func buildDSN(c GoPostgresConfiguration) (string, error) {
	extra := map[string]string{}
	if c.ConnectTimeout > 0 {
		extra["connect_timeout"] = strconv.Itoa(max(int(c.ConnectTimeout/time.Second), 1))
	}
	if v := strings.TrimSpace(c.ApplicationName); v != "" {
		extra["application_name"] = v
	}

	if raw := strings.TrimSpace(c.URL); raw != "" {
		if strings.HasPrefix(raw, "postgres://") || strings.HasPrefix(raw, "postgresql://") {
			u, err := url.Parse(raw)
			if err != nil {
				return "", errors.New("gopostgres: invalid URL")
			}
			q := u.Query()
			for k, v := range extra {
				if !q.Has(k) {
					q.Set(k, v)
				}
			}
			u.RawQuery = q.Encode()
			return u.String(), nil
		}
		// "key=value" connection string.
		for _, k := range []string{"connect_timeout", "application_name"} {
			if v, ok := extra[k]; ok && !strings.Contains(raw, k+"=") {
				raw += " " + k + "=" + quoteValue(v)
			}
		}
		return raw, nil
	}

	user := orDefault(strings.TrimSpace(c.User), "postgres")
	u := &url.URL{
		Scheme: "postgres",
		User:   url.User(user),
		Host: net.JoinHostPort(
			orDefault(strings.TrimSpace(c.Host), "localhost"),
			orDefault(strings.TrimSpace(c.Port), "5432"),
		),
		Path: "/" + orDefault(strings.TrimSpace(c.Database), "postgres"),
	}
	if c.Password != "" {
		u.User = url.UserPassword(user, c.Password)
	}
	q := url.Values{}
	q.Set("sslmode", orDefault(strings.TrimSpace(c.SSLMode), "disable"))
	for k, v := range extra {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// describeTarget returns user@host:port/database for logs, never the password.
func describeTarget(dsn string) string {
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return "postgres (unparsable connection string)"
	}
	return fmt.Sprintf("%s@%s/%s", cfg.User, net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))), cfg.Database)
}

func quoteValue(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `'`, `\'`)
	return "'" + v + "'"
}

func newGormLogger(isProduction bool, c GoPostgresConfiguration, log *logrus.Logger) grmlog.Interface {
	level := grmlog.Warn // slow queries and errors
	if c.EnableQueryLogging {
		level = grmlog.Info // every query
	}
	return grmlog.New(
		log.WithField("source", "gorm"),
		grmlog.Config{
			SlowThreshold:             orDefault(c.SlowSqlThreshold, defaultSlowThreshold),
			LogLevel:                  level,
			IgnoreRecordNotFoundError: true,
			Colorful:                  !isProduction,
		},
	)
}

func defaultLogger(isProduction bool) *logrus.Logger {
	return gologger.NewLogger(
		gologger.SetIsProduction(isProduction),
		gologger.SetServiceName("GoPostgres Database"),
		gologger.SetPrettyPrint(true),
	)
}

func orDefault[T comparable](v, def T) T {
	var zero T
	if v == zero {
		return def
	}
	return v
}
