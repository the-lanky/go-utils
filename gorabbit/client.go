package gorabbit

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/rabbitmq/amqp091-go"
	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
)

const openTimeout = 30 * time.Second

type settings struct {
	url       string
	exchange  string
	configure []func(*amqp091.Config)
}

// Option customizes Open.
type Option func(*settings)

// WithURL sets an AMQP or AMQPS URL in place of the separate connection fields.
func WithURL(dsn string) Option {
	return func(s *settings) { s.url = dsn }
}

// WithExchange sets the topic exchange that Publish sends to and Consume
// declares and binds queues to. The default is "exchange". Publishers and
// consumers of the same topics must use the same name.
func WithExchange(name string) Option {
	return func(s *settings) { s.exchange = name }
}

// WithAMQPConfig adjusts the driver options before each connection is opened.
func WithAMQPConfig(configure func(*amqp091.Config)) Option {
	return func(s *settings) { s.configure = append(s.configure, configure) }
}

// Open connects to RabbitMQ and opens a publishing channel.
func Open(ctx context.Context, cfg GoRabbitConfiguration, log *zap.Logger, opts ...Option) (*Client, error) {
	if len(cfg.Secret) > 0 {
		if err := validateKey(cfg.Secret); err != nil {
			return nil, fmt.Errorf("gorabbit: invalid secret: %w", err)
		}
	}
	dsn := url.URL{
		Scheme: "amqp", Host: net.JoinHostPort(cfg.Host, cfg.Port),
		User: url.UserPassword(cfg.User, cfg.Password), Path: "/",
	}
	s := settings{url: dsn.String(), exchange: defaultExchange}
	for _, opt := range opts {
		opt(&s)
	}
	if _, err := amqp091.ParseURI(s.url); err != nil {
		return nil, errors.New("gorabbit: invalid AMQP URL")
	}
	if strings.TrimSpace(s.exchange) == "" {
		return nil, errors.New("gorabbit: exchange name is required")
	}
	conn, channel, _, err := s.connect(ctx)
	if err != nil {
		return nil, err
	}
	lifetime, cancel := context.WithCancel(context.Background())
	log = baseLogger(log).Named("GoRabbit")
	gologger.FromContext(ctx, log).Info("rabbitmq connected")
	return &Client{
		acn: conn, ach: channel, log: log, settings: s, lifetime: lifetime, cancel: cancel,
		withMessageEncryption: len(cfg.Secret) > 0, cr: initCrypto(cfg.Secret), conf: cfg,
	}, nil
}

func (s settings) connect(ctx context.Context) (*amqp091.Connection, *amqp091.Channel, net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	cfg := amqp091.Config{Locale: "en_US"}
	for _, configure := range s.configure {
		configure(&cfg)
	}
	if cfg.TLSClientConfig != nil {
		cfg.TLSClientConfig = cfg.TLSClientConfig.Clone()
	}
	dial := cfg.Dial
	var socket net.Conn
	var stop func() bool
	cfg.Dial = func(network, address string) (net.Conn, error) {
		var err error
		if dial == nil {
			socket, err = (&net.Dialer{}).DialContext(ctx, network, address)
		} else {
			socket, err = dial(network, address)
		}
		if err != nil {
			return nil, err
		}
		stop = context.AfterFunc(ctx, func() { _ = socket.Close() })
		return socket, nil
	}
	conn, err := amqp091.DialConfig(s.url, cfg)
	var ch *amqp091.Channel
	if err == nil {
		ch, err = conn.Channel()
	}
	if stop != nil {
		stop()
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		if socket != nil {
			_ = socket.Close()
		}
		return nil, nil, nil, fmt.Errorf("gorabbit: connect: %w", err)
	}
	return conn, ch, socket, nil
}

func baseLogger(log *zap.Logger) *zap.Logger {
	if log == nil {
		return gologger.NewLogger(gologger.SetServiceName("GoRabbit"))
	}
	return log
}

// Connection returns the underlying publishing connection.
func (r *Client) Connection() *amqp091.Connection { return r.acn }

// Channel returns the underlying publishing channel.
func (r *Client) Channel() *amqp091.Channel { return r.ach }

// Ping checks whether the publishing connection and channel are still open.
// The driver uses broker heartbeats to detect a broken connection.
func (r *Client) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.acn.IsClosed() || r.ach.IsClosed() || r.lifetime.Err() != nil {
		return amqp091.ErrClosed
	}
	return nil
}

// Close stops consumers and closes the publishing connection and its channel.
// The AMQP driver closes the channel as part of connection shutdown.
func (r *Client) Close() error {
	r.closeOnce.Do(func() {
		r.cancel()
		err := r.acn.CloseDeadline(time.Now().Add(5 * time.Second))
		if !errors.Is(err, amqp091.ErrClosed) {
			r.closeErr = err
		}
	})
	return r.closeErr
}

type legacyClient struct{ *Client }

// New opens the legacy client and logs fatally on failure.
//
// Deprecated: use Open for a client with context-aware consumers.
func New(cfg GoRabbitConfiguration, log *zap.Logger) GoRabbit {
	log = baseLogger(log)
	client, err := Open(context.Background(), cfg, log)
	if err != nil {
		log.Named("GoRabbit").Fatal("initialize rabbitmq failed", zap.Error(err))
	}
	return &legacyClient{client}
}

func (r *legacyClient) Close() {
	if err := r.Client.Close(); err != nil {
		r.log.Error("close connection failed", zap.Error(err))
	}
}
