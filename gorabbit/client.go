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
	"github.com/the-lanky/go-utils/v3/goencrypt"
	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
)

const (
	openTimeout           = 30 * time.Second
	defaultPrefetch       = 10
	defaultReconnectMin   = time.Second
	defaultReconnectMax   = 30 * time.Second
	defaultPublishTimeout = 10 * time.Second
)

type settings struct {
	url        string
	exchange   string
	appID      string
	configure  []func(*amqp091.Config)
	manualAck  bool
	prefetch   int
	deadLetter bool
	reconnect  bool
	// reconnectMin and reconnectMax bound the consumer's redial backoff.
	reconnectMin, reconnectMax time.Duration
	// publishTimeout limits all attempts of one Publish; 0 means no limit.
	publishTimeout time.Duration
	// aead makes Publish encrypt with AES-GCM.
	aead bool
	// publishHooks and consumeHooks run in the order they were given.
	publishHooks []PublishHook
	consumeHooks []ConsumeHook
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

// WithAppID sets the AppId property of every published message whose
// GoRabbitPublisherOption.AppId is empty, usually the service name.
func WithAppID(name string) Option {
	return func(s *settings) { s.appID = name }
}

// WithManualAck makes consumers acknowledge each message after its handler
// returns, instead of when it is delivered. A handler error or panic requeues
// the message once; if the redelivered message fails again it is rejected,
// which sends it to the queue's dead-letter exchange if it has one (see
// WithDeadLetter). Messages with no handler or that can't be decrypted are
// rejected at once.
func WithManualAck() Option {
	return func(s *settings) { s.manualAck = true }
}

// WithPrefetch limits how many unacknowledged messages the broker sends each
// consumer when manual ack is on. The default is 10; a queue's Concurrency
// raises it when larger. It has no effect with auto-ack.
func WithPrefetch(n int) Option {
	return func(s *settings) { s.prefetch = n }
}

// WithDeadLetter declares a direct exchange "<exchange>.dlx" and, for each
// consumed queue, a queue "<queue>.dlq" that receives its rejected messages.
// RabbitMQ refuses to redeclare an existing queue with different arguments,
// so enabling this for a queue that already exists needs that queue deleted
// or migrated first.
func WithDeadLetter() Option {
	return func(s *settings) { s.deadLetter = true }
}

// WithoutReconnect turns automatic reconnection off. Consume then returns an
// error when its connection drops, and Publish and Ping fail until the client
// is opened again.
func WithoutReconnect() Option {
	return func(s *settings) { s.reconnect = false }
}

// WithPublishTimeout sets the time limit shared by all attempts of one
// Publish call, retry waits included. The default is 10 seconds; 0 means
// only the caller's context limits it.
func WithPublishTimeout(d time.Duration) Option {
	return func(s *settings) { s.publishTimeout = d }
}

// WithAEAD makes Publish encrypt message bodies with AES-GCM, which detects
// modified messages, instead of AES-CFB. Consumers read both formats with or
// without this option, so upgrade every consumer of the exchange to a
// version that has it before turning it on for publishers. It needs
// GoRabbitConfiguration.Secret. AES-GCM becomes the default in the next
// major version.
func WithAEAD() Option {
	return func(s *settings) { s.aead = true }
}

// withReconnectBackoff changes the consumer redial backoff, for tests.
func withReconnectBackoff(min, max time.Duration) Option {
	return func(s *settings) { s.reconnectMin, s.reconnectMax = min, max }
}

// WithAMQPConfig adjusts the driver options before each connection is opened.
func WithAMQPConfig(configure func(*amqp091.Config)) Option {
	return func(s *settings) { s.configure = append(s.configure, configure) }
}

// PublishHook is called once per Publish, after the message is encoded and
// before the first attempt. It may change msg, for example to add headers,
// and returns a function, which may be nil, that is told the final result
// after any retries. gootel uses it to add trace context.
type PublishHook func(ctx context.Context, topic string, msg *amqp091.Publishing) (done func(err error))

// ConsumeHook is called for each delivery before its handler runs. It
// returns the context the handler gets, which must derive from ctx, and a
// function, which may be nil, that is told the outcome: nil when the handler
// succeeded, its error, an error for a panic, or the reason the message
// couldn't be handled (no handler, undecryptable). gootel uses it to
// continue the publisher's trace.
type ConsumeHook func(ctx context.Context, queue string, msg amqp091.Delivery) (context.Context, func(err error))

// WithPublishHook adds h to every Publish. Hooks run in the order given.
func WithPublishHook(h PublishHook) Option {
	return func(s *settings) { s.publishHooks = append(s.publishHooks, h) }
}

// WithConsumeHook adds h to every delivery that Consume and ConsumeQueues
// handle. Hooks run in the order given; each gets the context the previous
// one returned.
func WithConsumeHook(h ConsumeHook) Option {
	return func(s *settings) { s.consumeHooks = append(s.consumeHooks, h) }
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
	s := settings{
		url: dsn.String(), exchange: defaultExchange, prefetch: defaultPrefetch, reconnect: true,
		reconnectMin: defaultReconnectMin, reconnectMax: defaultReconnectMax,
		publishTimeout: defaultPublishTimeout,
	}
	for _, opt := range opts {
		opt(&s)
	}
	if _, err := amqp091.ParseURI(s.url); err != nil {
		return nil, errors.New("gorabbit: invalid AMQP URL")
	}
	if strings.TrimSpace(s.exchange) == "" {
		return nil, errors.New("gorabbit: exchange name is required")
	}
	if s.prefetch < 1 {
		return nil, errors.New("gorabbit: prefetch must be at least 1")
	}
	if s.reconnectMin <= 0 || s.reconnectMax < s.reconnectMin {
		return nil, errors.New("gorabbit: invalid reconnect backoff")
	}
	if s.publishTimeout < 0 {
		return nil, errors.New("gorabbit: publish timeout must be nonnegative")
	}
	if s.aead && cfg.Secret == "" {
		return nil, errors.New("gorabbit: WithAEAD needs a secret")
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
		withMessageEncryption: len(cfg.Secret) > 0, cr: initCrypto(cfg.Secret, s.cryptoOptions()...), conf: cfg,
	}, nil
}

// cryptoOptions returns the goencrypt options for the message encoder.
func (s settings) cryptoOptions() []goencrypt.Option {
	if s.aead {
		return []goencrypt.Option{goencrypt.WithAEAD()}
	}
	return nil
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
		return gologger.Fallback("GoRabbit")
	}
	return log
}

// Connection returns the current publishing connection. After a reconnect
// it is a new connection, so don't keep the value.
func (r *Client) Connection() *amqp091.Connection {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.acn
}

// Channel returns the current publishing channel. After a reconnect it is a
// new channel, so don't keep the value.
func (r *Client) Channel() *amqp091.Channel {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ach
}

// Ping checks whether the publishing connection and channel are open. The
// driver uses broker heartbeats to detect a broken connection. With
// reconnect on (the default), Ping reopens a closed connection within ctx,
// so readiness recovers once the broker is back.
func (r *Client) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := r.publishChannel(ctx)
	return err
}

// publishChannel returns an open publishing channel, reopening the
// connection or channel when reconnect is on. It never reopens after Close.
func (r *Client) publishChannel(ctx context.Context) (*amqp091.Channel, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lifetime.Err() != nil {
		return nil, amqp091.ErrClosed
	}
	if !r.acn.IsClosed() && !r.ach.IsClosed() {
		return r.ach, nil
	}
	if !r.settings.reconnect {
		return nil, amqp091.ErrClosed
	}
	conn, ch, _, err := r.settings.connect(ctx)
	if err != nil {
		return nil, err
	}
	if !r.acn.IsClosed() {
		_ = r.acn.Close() // only the channel had closed
	}
	r.acn, r.ach = conn, ch
	gologger.FromContext(ctx, r.log).Info("rabbitmq reconnected")
	return ch, nil
}

// Close stops consumers and closes the publishing connection and its channel.
// The AMQP driver closes the channel as part of connection shutdown.
func (r *Client) Close() error {
	r.closeOnce.Do(func() {
		r.cancel()
		r.mu.Lock()
		acn := r.acn
		r.mu.Unlock()
		err := acn.CloseDeadline(time.Now().Add(5 * time.Second))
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
