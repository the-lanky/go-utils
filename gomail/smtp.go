package gomail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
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
	conf     GoMailConfig
	host     string
	port     int
	username string
	password string
	smtp     SMTPOptions
	timeout  time.Duration
	log      *zap.Logger
	tmpl     templates
}

// SMTPOptions are the connection settings that GoMailConfig doesn't cover.
type SMTPOptions struct {
	// TLSConfig is used for STARTTLS and for implicit TLS. Its ServerName
	// defaults to the configured host.
	TLSConfig *tls.Config
	// SSL connects with implicit TLS instead of STARTTLS. It defaults to
	// true on port 465.
	SSL bool
	// Auth replaces the default authentication (CRAM-MD5 when the server
	// offers it, otherwise PLAIN). It must support use from concurrent
	// connections.
	Auth smtp.Auth
	// LocalName is the host name sent with HELO/EHLO ("localhost" when empty).
	LocalName string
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

// WithSMTPOptions adjusts connection settings such as TLSConfig, SSL, Auth
// and LocalName.
func WithSMTPOptions(configure func(*SMTPOptions)) Option {
	return func(m *Mailer) { configure(&m.smtp) }
}

// WithDialerOptions adjusts settings such as TLSConfig, SSL, and Auth
// through a gopkg.in/gomail.v2 Dialer. Changes to Host, Port, Username and
// Password apply too.
//
// Deprecated: use WithSMTPOptions.
func WithDialerOptions(configure func(*mail.Dialer)) Option {
	return func(m *Mailer) {
		d := m.legacyDialer()
		configure(&d)
		m.host, m.port, m.username, m.password = d.Host, d.Port, d.Username, d.Password
		m.smtp = SMTPOptions{TLSConfig: d.TLSConfig, SSL: d.SSL, Auth: d.Auth, LocalName: d.LocalName}
	}
}

func newMailer(conf GoMailConfig) *Mailer {
	return &Mailer{
		conf: conf, host: conf.Host, port: conf.Port, username: conf.Username, password: conf.Password,
		smtp:    SMTPOptions{SSL: conf.Port == 465},
		timeout: 10 * time.Second,
	}
}

func (m *Mailer) legacyDialer() mail.Dialer {
	return mail.Dialer{
		Host: m.host, Port: m.port, Username: m.username, Password: m.password,
		Auth: m.smtp.Auth, SSL: m.smtp.SSL, TLSConfig: m.smtp.TLSConfig, LocalName: m.smtp.LocalName,
	}
}

// Open builds a mailer. Ping checks the SMTP server without sending mail.
func Open(conf GoMailConfig, opts ...Option) (*Mailer, error) {
	m := newMailer(conf)
	for _, opt := range opts {
		opt(m)
	}
	if strings.TrimSpace(m.host) == "" || m.port < 1 || m.port > 65535 {
		return nil, errors.New("gomail: valid SMTP host and port are required")
	}
	if m.timeout < 0 {
		return nil, errors.New("gomail: SMTP timeout must be nonnegative")
	}
	if m.smtp.TLSConfig != nil {
		m.smtp.TLSConfig = m.smtp.TLSConfig.Clone()
	}
	if m.log == nil {
		m.log = gologger.Fallback("GoMail")
	}
	m.log = m.log.Named("GoMail")
	return m, nil
}

// Dialer returns the SMTP settings as a gopkg.in/gomail.v2 Dialer.
//
// Deprecated: the mailer no longer uses gomail.v2; GoMailConfig and
// WithSMTPOptions hold these settings.
func (m *Mailer) Dialer() mail.Dialer {
	dialer := m.legacyDialer()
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
	socket, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(m.host, strconv.Itoa(m.port)))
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
	o := m.smtp
	tlsConfig := &tls.Config{ServerName: m.host}
	if o.TLSConfig != nil {
		tlsConfig = o.TLSConfig.Clone()
		if tlsConfig.ServerName == "" {
			tlsConfig.ServerName = m.host
		}
	}
	if o.SSL {
		socket = tls.Client(socket, tlsConfig)
	}
	client, err := smtp.NewClient(socket, m.host)
	if err != nil {
		return err
	}
	if o.LocalName != "" {
		if err := client.Hello(o.LocalName); err != nil {
			return err
		}
	}
	if !o.SSL {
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
	if m.smtp.Auth != nil {
		return client.Auth(m.smtp.Auth)
	}
	if m.username == "" {
		return nil
	}
	_, auths := client.Extension("AUTH")
	for _, mechanism := range strings.Fields(auths) {
		if mechanism == "CRAM-MD5" {
			return client.Auth(smtp.CRAMMD5Auth(m.username, m.password))
		}
	}
	for _, mechanism := range strings.Fields(auths) {
		if mechanism == "PLAIN" {
			return client.Auth(smtp.PlainAuth("", m.username, m.password, m.host))
		}
	}
	return errors.New("SMTP server does not offer CRAM-MD5 or PLAIN authentication")
}

func sendSMTP(c *smtp.Client, from string, to []string, data []byte) error {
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
	if _, err := w.Write(data); err != nil {
		return err
	}
	return w.Close()
}
