// Package goredis wraps go-redis with a JSON cache, cache-aside loading,
// distributed locks, rate limiting, idempotency keys, Pub/Sub and Streams
// consumer groups. Every helper works on keys under the configured KeyPrefix;
// Client gives the raw go-redis client for anything else.
//
// Requires Redis 6.2 or newer.
package goredis

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/the-lanky/go-utils/v3/gologger"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
)

// ErrNotFound is returned when a key does not exist (or holds a cached "not found").
// errors.Is(err, redis.Nil) is also true for it, so code written against
// earlier versions, which returned redis.Nil, keeps working.
var ErrNotFound error = notFoundError{}

type notFoundError struct{}

func (notFoundError) Error() string        { return "goredis: not found" }
func (notFoundError) Is(target error) bool { return target == redis.Nil }

// GoRedisConfig configures the connection. Zero values use go-redis defaults.
//
// Set URL (redis:// or rediss://) or the individual fields; URL wins for the
// fields it carries. Give several Addrs for a Cluster, or MasterName for Sentinel.
type GoRedisConfig struct {
	URL        string   `mapstructure:"url"`
	Addr       string   `mapstructure:"address"`
	Addrs      []string `mapstructure:"addresses"`
	MasterName string   `mapstructure:"master_name"`
	Username   string   `mapstructure:"username"`
	Password   string   `mapstructure:"password"`
	Database   int      `mapstructure:"database"`
	TLS        bool     `mapstructure:"tls"`
	ClientName string   `mapstructure:"client_name"`

	PoolSize     int           `mapstructure:"pool_size"`
	MinIdleConns int           `mapstructure:"min_idle_conns"`
	MaxRetries   int           `mapstructure:"max_retries"`
	DialTimeout  time.Duration `mapstructure:"dial_timeout"`
	ReadTimeout  time.Duration `mapstructure:"read_timeout"`
	WriteTimeout time.Duration `mapstructure:"write_timeout"`
	PoolTimeout  time.Duration `mapstructure:"pool_timeout"`

	// KeyPrefix namespaces every key the helpers touch: "orders" makes
	// "user:1" into "orders:user:1".
	KeyPrefix string `mapstructure:"key_prefix"`

	// NotFoundTTL caches a loader's ErrNotFound in GetOrLoad for this long.
	// Zero disables negative caching.
	NotFoundTTL time.Duration `mapstructure:"not_found_ttl"`
	// TTLJitter randomises GetOrLoad TTLs by up to this fraction (0.1 = ±10%)
	// so keys written together don't expire together. Zero uses 0.1; negative disables.
	TTLJitter float64 `mapstructure:"ttl_jitter"`
}

// GoRedis is the client returned by Open and New.
type GoRedis interface {
	// Client returns the underlying go-redis client. Keys passed to it are not
	// prefixed: build them with Key.
	Client() redis.UniversalClient
	// Key joins parts with ":" and adds KeyPrefix.
	Key(parts ...string) string
	Ping(ctx context.Context) error
	Close() error

	// Save stores value as JSON. ttl 0 means no expiry.
	Save(ctx context.Context, key string, value any, ttl time.Duration) error
	// Get decodes the JSON at key into dest, or returns ErrNotFound.
	Get(ctx context.Context, key string, dest any) error
	Delete(ctx context.Context, keys ...string) error
	// DeleteByPattern removes keys matching pattern (prefixed) using SCAN and UNLINK.
	DeleteByPattern(ctx context.Context, pattern string, batch int64) error
	// SetNX stores value as JSON only if key does not exist and reports whether it did.
	SetNX(ctx context.Context, key string, value any, ttl time.Duration) (bool, error)

	// GetOrLoad reads key into dest; on a miss it calls load once per key across
	// concurrent callers, caches the result for ttl and decodes it into dest.
	GetOrLoad(ctx context.Context, key string, ttl time.Duration, dest any, load func(ctx context.Context) (any, error)) error

	// TryLock takes the lock once or returns ErrLockNotAcquired.
	TryLock(ctx context.Context, key string, ttl time.Duration) (*Lock, error)
	// Lock retries until the lock is taken or ctx is done.
	Lock(ctx context.Context, key string, ttl time.Duration) (*Lock, error)

	// Allow counts one hit against key in a sliding window of the given size.
	Allow(ctx context.Context, key string, limit int, window time.Duration) (RateLimitResult, error)

	// Idempotent runs fn at most once per key within ttl and stores its result.
	Idempotent(ctx context.Context, key string, ttl time.Duration, dest any, fn func(ctx context.Context) (any, error)) (replayed bool, err error)

	// Publish sends value as JSON on a Pub/Sub channel (prefixed).
	Publish(ctx context.Context, channel string, value any) error
	// Subscribe calls handler for each message until ctx is done.
	Subscribe(ctx context.Context, handler MessageHandler, channels ...string) error

	// Produce appends value as JSON to a stream (prefixed) and returns its ID.
	Produce(ctx context.Context, stream string, value any, opts ...ProduceOption) (string, error)
	// Consume reads a stream through a consumer group until ctx is done.
	Consume(ctx context.Context, cfg ConsumerConfig, handler StreamHandler) error
}

// Option customises Open.
type Option func(*settings)

type settings struct {
	debug  bool
	modify func(*redis.UniversalOptions)
}

// WithDebug logs each operation's key at Debug level. Values are never logged.
func WithDebug(on bool) Option { return func(s *settings) { s.debug = on } }

// WithRedisOptions edits the go-redis options after the config is applied.
func WithRedisOptions(fn func(*redis.UniversalOptions)) Option {
	return func(s *settings) { s.modify = fn }
}

type rds struct {
	rdb    redis.UniversalClient
	conf   GoRedisConfig
	log    *zap.Logger
	debug  bool
	prefix string
	flight singleflight.Group
}

// Open connects and pings Redis, returning an error instead of exiting.
func Open(ctx context.Context, conf GoRedisConfig, log *zap.Logger, opts ...Option) (GoRedis, error) {
	if log == nil {
		log = gologger.NewLogger(
			gologger.SetIsProduction(true),
			gologger.SetServiceName("GoRedis"),
		)
	}
	log = log.Named("GoRedis")
	var s settings
	for _, o := range opts {
		o(&s)
	}

	uo, err := universalOptions(conf)
	if err != nil {
		return nil, err
	}
	if s.modify != nil {
		s.modify(uo)
	}

	client := redis.NewUniversalClient(uo)
	target := describeTarget(uo)
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("goredis: connect %s: %w", target, err)
	}
	log.Info("connected to redis", zap.String("target", target))

	return &rds{
		rdb:    client,
		conf:   conf,
		log:    log,
		debug:  s.debug,
		prefix: normalisePrefix(conf.KeyPrefix),
	}, nil
}

// New is Open with a 5 second timeout that stops the program on failure.
func New(conf GoRedisConfig, log *zap.Logger, withDebug bool) GoRedis {
	if log == nil {
		log = gologger.NewLogger(
			gologger.SetIsProduction(true),
			gologger.SetServiceName("GoRedis"),
		)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, err := Open(ctx, conf, log, WithDebug(withDebug))
	if err != nil {
		log.Named("GoRedis").Fatal("redis connect failed", zap.Error(err))
	}
	return r
}

func universalOptions(conf GoRedisConfig) (*redis.UniversalOptions, error) {
	uo := &redis.UniversalOptions{
		Addrs:      conf.Addrs,
		MasterName: conf.MasterName,
		Username:   conf.Username,
		Password:   conf.Password,
		DB:         conf.Database,
		ClientName: conf.ClientName,
	}
	if len(uo.Addrs) == 0 && conf.Addr != "" {
		uo.Addrs = []string{conf.Addr}
	}
	if conf.TLS {
		uo.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}

	if conf.URL != "" {
		o, err := redis.ParseURL(conf.URL)
		if err != nil {
			return nil, fmt.Errorf("goredis: parse url: %w", err)
		}
		uo.Addrs = []string{o.Addr}
		uo.DB = o.DB
		if o.Username != "" {
			uo.Username = o.Username
		}
		if o.Password != "" {
			uo.Password = o.Password
		}
		if o.TLSConfig != nil {
			uo.TLSConfig = o.TLSConfig
		}
		if o.ClientName != "" {
			uo.ClientName = o.ClientName
		}
	}
	if len(uo.Addrs) == 0 {
		return nil, errors.New("goredis: no address: set URL, Addr or Addrs")
	}

	uo.PoolSize = conf.PoolSize
	uo.MinIdleConns = conf.MinIdleConns
	uo.MaxRetries = conf.MaxRetries
	uo.DialTimeout = conf.DialTimeout
	uo.ReadTimeout = conf.ReadTimeout
	uo.WriteTimeout = conf.WriteTimeout
	uo.PoolTimeout = conf.PoolTimeout
	return uo, nil
}

// describeTarget names the server for logs without the password.
func describeTarget(uo *redis.UniversalOptions) string {
	scheme := "redis"
	if uo.TLSConfig != nil {
		scheme = "rediss"
	}
	addrs := strings.Join(uo.Addrs, ",")
	switch {
	case uo.MasterName != "":
		return fmt.Sprintf("sentinel %s@%s", uo.MasterName, addrs)
	case len(uo.Addrs) > 1:
		return fmt.Sprintf("cluster %s://%s", scheme, addrs)
	default:
		return fmt.Sprintf("%s://%s/%d", scheme, addrs, uo.DB)
	}
}

func normalisePrefix(p string) string {
	p = strings.TrimSuffix(p, ":")
	if p == "" {
		return ""
	}
	return p + ":"
}

func (r *rds) Client() redis.UniversalClient { return r.rdb }

func (r *rds) Key(parts ...string) string { return r.prefix + strings.Join(parts, ":") }

func (r *rds) Ping(ctx context.Context) error { return r.rdb.Ping(ctx).Err() }

func (r *rds) Close() error { return r.rdb.Close() }

// logger returns the client's logger with the fields stored in ctx, such as
// the request ID added by gomiddleware.RequestID.
func (r *rds) logger(ctx context.Context) *zap.Logger {
	return gologger.FromContext(ctx, r.log)
}

// debugOp logs one operation at Debug level when WithDebug is on.
func (r *rds) debugOp(ctx context.Context, op string, fields ...zap.Field) {
	if r.debug {
		r.logger(ctx).Debug(op, fields...)
	}
}

func (r *rds) Save(ctx context.Context, key string, value any, ttl time.Duration) error {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("goredis: encode %s: %w", key, err)
	}
	r.debugOp(ctx, "SET", zap.String("key", r.Key(key)))
	return r.rdb.Set(ctx, r.Key(key), data, ttl).Err()
}

func (r *rds) Get(ctx context.Context, key string, dest any) error {
	r.debugOp(ctx, "GET", zap.String("key", r.Key(key)))
	data, err := r.rdb.Get(ctx, r.Key(key)).Bytes()
	if errors.Is(err, redis.Nil) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return decode(key, data, dest)
}

func decode(key string, data []byte, dest any) error {
	if isNotFoundMarker(data) {
		return ErrNotFound
	}
	if err := json.Unmarshal(data, dest); err != nil {
		return fmt.Errorf("goredis: decode %s: %w", key, err)
	}
	return nil
}

func (r *rds) Delete(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	full := make([]string, len(keys))
	for i, k := range keys {
		full[i] = r.Key(k)
	}
	r.debugOp(ctx, "DEL", zap.Strings("keys", full))
	if _, ok := r.rdb.(*redis.ClusterClient); ok {
		return unlinkEach(ctx, r.rdb, full)
	}
	return r.rdb.Del(ctx, full...).Err()
}

func (r *rds) DeleteByPattern(ctx context.Context, pattern string, batch int64) error {
	if batch <= 0 {
		batch = 100
	}
	match := r.Key(pattern)
	r.debugOp(ctx, "SCAN+UNLINK", zap.String("pattern", match))
	if c, ok := r.rdb.(*redis.ClusterClient); ok {
		return c.ForEachMaster(ctx, func(ctx context.Context, node *redis.Client) error {
			return scanUnlink(ctx, node, match, batch, false)
		})
	}
	return scanUnlink(ctx, r.rdb, match, batch, true)
}

func scanUnlink(ctx context.Context, c redis.Cmdable, match string, batch int64, multiKey bool) error {
	var cursor uint64
	for {
		keys, next, err := c.Scan(ctx, cursor, match, batch).Result()
		if err != nil {
			return err
		}
		if len(keys) > 0 {
			if multiKey {
				err = c.Unlink(ctx, keys...).Err()
			} else {
				err = unlinkEach(ctx, c, keys)
			}
			if err != nil {
				return err
			}
		}
		if cursor = next; cursor == 0 {
			return nil
		}
	}
}

// unlinkEach unlinks keys one per command, as a Cluster rejects multi-key
// commands that span hash slots.
func unlinkEach(ctx context.Context, c redis.Cmdable, keys []string) error {
	_, err := c.Pipelined(ctx, func(p redis.Pipeliner) error {
		for _, k := range keys {
			p.Unlink(ctx, k)
		}
		return nil
	})
	return err
}

func (r *rds) SetNX(ctx context.Context, key string, value any, ttl time.Duration) (bool, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return false, fmt.Errorf("goredis: encode %s: %w", key, err)
	}
	r.debugOp(ctx, "SET NX", zap.String("key", r.Key(key)))
	return r.rdb.SetNX(ctx, r.Key(key), data, ttl).Result()
}
