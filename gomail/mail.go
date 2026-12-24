package gomail

import (
	"bytes"
	"context"
	"errors"
	"net/smtp"
	"path/filepath"
	"sync/atomic"
	"text/template"
)

// GoMailConfig contains the SMTP endpoint, credentials, and message defaults.
type GoMailConfig struct {
	Host         string `mapstructure:"host"`
	Port         int    `mapstructure:"port"`
	Username     string `mapstructure:"username"`
	Password     string `mapstructure:"password"`
	From         string `mapstructure:"from"`
	RootTemplate string `mapstructure:"rootTemplate"`
}

// SendMailOption is the legacy email type.
//
// Deprecated: use Message with Mailer.Send.
type SendMailOption struct {
	Subject string
	// Body is the HTML body.
	Body string
	// To, Cc and Bcc are the recipients; a message needs at least one.
	// Bcc addresses receive the message but never appear in its headers.
	To []string
	// From is the sender. GoMailConfig.From is used when it is empty.
	From string
	// Attachments are paths of files to attach.
	Attachments []string
	// Text is an optional plain-text version of Body. When set, the message
	// carries both, and mail clients show the one they prefer.
	Text string
	Cc   []string
	Bcc  []string
	// ReplyTo is the address replies go to, when it differs from From.
	ReplyTo string
	// Inline are paths of images shown inside Body. The HTML refers to each
	// by its file name: <img src="cid:logo.png"> for "assets/logo.png".
	Inline []string
}

// Message is an email for Mailer.Send: headers, an HTML body with an
// optional plain-text version, attachments and inline images.
type Message SendMailOption

var defaultMailer atomic.Pointer[Mailer]

// Init sets the default SMTP configuration for the legacy helpers.
//
// Deprecated: use Open and keep the returned mailer.
func Init(conf GoMailConfig) {
	defaultMailer.Store(newMailer(conf))
}

// NewEmail builds a message for the legacy helpers.
//
// Deprecated: construct a Message directly.
func NewEmail(subject string, to []string, from string, attachments []string) *SendMailOption {
	return &SendMailOption{Subject: subject, To: to, From: from, Attachments: attachments}
}

// LoadTemplate renders an HTML body using the legacy template directory.
//
// Deprecated: use Mailer.RenderHTMLTemplate.
func (o *SendMailOption) LoadTemplate(templateName string, data any) error {
	root := ""
	if m := defaultMailer.Load(); m != nil {
		root = m.conf.RootTemplate
	}
	body, err := renderTemplate(root, templateName, data)
	if err != nil {
		return err
	}
	o.Body = body
	return nil
}

// SendMail sends an email with the default SMTP configuration.
//
// Deprecated: use Mailer.Send.
func (o *SendMailOption) SendMail(body string) error {
	m := defaultMailer.Load()
	if m == nil {
		return errors.New("gomail: Init must be called before SendMail")
	}
	msg := Message(*o)
	if body != "" {
		msg.Body = body
	}
	return m.send(context.Background(), msg)
}

func renderTemplate(root, name string, data any) (string, error) {
	t, err := template.ParseFiles(filepath.Join(root, name))
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// Send sends one message and closes its SMTP connection.
func (m *Mailer) Send(ctx context.Context, msg Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.send(ctx, msg)
}

func (m *Mailer) send(ctx context.Context, msg Message) error {
	out, err := m.message(msg)
	if err != nil {
		return err
	}
	return m.withSMTP(ctx, func(client *smtp.Client) error {
		if err := m.authenticate(client); err != nil {
			return err
		}
		return sendSMTP(client, out.from, out.to, out.data)
	})
}
