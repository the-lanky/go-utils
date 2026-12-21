package gomail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/the-lanky/go-utils/v3/gologger"
	"go.uber.org/zap"
	mail "gopkg.in/gomail.v2"
)

// Mailer holds immutable SMTP configuration and opens a connection per operation.
type Mailer struct {
	conf    GoMailConfig
	dialer  mail.Dialer
	timeout time.Duration
	log     *zap.Logger
	tmpl    templates
}

// Option customizes Open.
type Option func(*Mailer)

// WithLogger sets the logger used for SMTP operations.
func WithLogger(log *zap.Logger) Option { return func(m *Mailer) { m.log = log } }

// WithTimeout sets a timeout for the SMTP operation. Zero uses only the
// caller's context deadline.
func WithTimeout(timeout time.Duration) Option {
	return func(m *Mailer) { m.timeout = timeout }
}

// WithDialerOptions adjusts settings such as TLSConfig, SSL, and Auth.
// An explicit Auth must support use from concurrent connections.
func WithDialerOptions(configure func(*mail.Dialer)) Option {
	return func(m *Mailer) { configure(&m.dialer) }
}

func newMailer(conf GoMailConfig) *Mailer {
	return &Mailer{
		conf: conf, dialer: *mail.NewDialer(conf.Host, conf.Port, conf.Username, conf.Password),
		timeout: 10 * time.Second,
	}
}

// Open builds a mailer. Ping checks the SMTP server without sending mail.
func Open(conf GoMailConfig, opts ...Option) (*Mailer, error) {
	m := newMailer(conf)
	for _, opt := range opts {
		opt(m)
	}
	if strings.TrimSpace(m.dialer.Host) == "" || m.dialer.Port < 1 || m.dialer.Port > 65535 {
		return nil, errors.New("gomail: valid SMTP host and port are required")
	}
	if m.timeout < 0 {
		return nil, errors.New("gomail: SMTP timeout must be nonnegative")
	}
	if m.dialer.TLSConfig != nil {
		m.dialer.TLSConfig = m.dialer.TLSConfig.Clone()
	}
	if m.log == nil {
		m.log = gologger.Fallback("GoMail")
	}
	m.log = m.log.Named("GoMail")
	return m, nil
}

// Dialer returns a copy of the underlying gomail dialer configuration.
func (m *Mailer) Dialer() mail.Dialer {
	dialer := m.dialer
	if dialer.TLSConfig != nil {
		dialer.TLSConfig = dialer.TLSConfig.Clone()
	}
	return dialer
}

// RenderTemplate renders a template in the configured template directory
// with text/template, which does not escape values for HTML.
//
// Deprecated: use RenderHTMLTemplate, which escapes values.
func (m *Mailer) RenderTemplate(name string, data any) (string, error) {
	return renderTemplate(m.conf.RootTemplate, name, data)
}

// Ping dials the server and sends NOOP after negotiating SMTP.
func (m *Mailer) Ping(ctx context.Context) error {
	return m.withSMTP(ctx, (*smtp.Client).Noop)
}

// Close implements the resource lifecycle. Each operation closes its own connection.
func (m *Mailer) Close() error { return nil }

func (m *Mailer) withSMTP(ctx context.Context, action func(*smtp.Client) error) error {
	if m.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, m.timeout)
		defer cancel()
	}
	host := m.dialer.Host
	socket, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(m.dialer.Port)))
	if err != nil {
		return fmt.Errorf("gomail: dial: %w", err)
	}
	defer socket.Close()
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()

	err = m.runSMTP(socket, action)
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		gologger.FromContext(ctx, m.log).Debug("smtp operation failed", zap.Error(err))
		return fmt.Errorf("gomail: SMTP: %w", err)
	}
	return nil
}

func (m *Mailer) runSMTP(socket net.Conn, action func(*smtp.Client) error) error {
	d := m.dialer
	tlsConfig := &tls.Config{ServerName: d.Host}
	if d.TLSConfig != nil {
		tlsConfig = d.TLSConfig.Clone()
		if tlsConfig.ServerName == "" {
			tlsConfig.ServerName = d.Host
		}
	}
	if d.SSL {
		socket = tls.Client(socket, tlsConfig)
	}
	client, err := smtp.NewClient(socket, d.Host)
	if err != nil {
		return err
	}
	if d.LocalName != "" {
		if err := client.Hello(d.LocalName); err != nil {
			return err
		}
	}
	if !d.SSL {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsConfig); err != nil {
				return err
			}
		}
	}
	if err := action(client); err != nil {
		return err
	}
	// A successful DATA response means the server has accepted the message.
	// A later QUIT failure cannot undo that acceptance.
	_ = client.Quit()
	return nil
}

func (m *Mailer) authenticate(client *smtp.Client) error {
	d := m.dialer
	if d.Auth != nil {
		return client.Auth(d.Auth)
	}
	if d.Username == "" {
		return nil
	}
	_, auths := client.Extension("AUTH")
	for _, mechanism := range strings.Fields(auths) {
		if mechanism == "CRAM-MD5" {
			return client.Auth(smtp.CRAMMD5Auth(d.Username, d.Password))
		}
	}
	for _, mechanism := range strings.Fields(auths) {
		if mechanism == "PLAIN" {
			return client.Auth(smtp.PlainAuth("", d.Username, d.Password, d.Host))
		}
	}
	return errors.New("SMTP server does not offer CRAM-MD5 or PLAIN authentication")
}

func sendSMTP(c *smtp.Client, from string, to []string, msg io.WriterTo) error {
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, addr := range to {
		if err := c.Rcpt(addr); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := msg.WriteTo(w); err != nil {
		return err
	}
	return w.Close()
}
