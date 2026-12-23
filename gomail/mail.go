package gomail

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/smtp"
	"path/filepath"
	"sync/atomic"
	"text/template"

	mail "gopkg.in/gomail.v2"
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
	Subject     string
	Body        string
	To          []string
	From        string
	Attachments []string
}

// Message contains the headers, HTML body, and paths of files to attach.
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
	raw, err := m.message(msg)
	if err != nil {
		return err
	}
	// The legacy dialer selects and caches an auth mechanism on first use.
	// Copy it per send to retain that behavior without shared mutations.
	dialer := m.Dialer()
	return dialer.DialAndSend(raw)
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

func (m *Mailer) message(msg Message) (*mail.Message, error) {
	if msg.From == "" {
		msg.From = m.conf.From
	}
	if msg.From == "" {
		return nil, errors.New("gomail: no sender, set From on the email or in GoMailConfig")
	}
	if len(msg.To) == 0 {
		return nil, errors.New("gomail: no recipients")
	}

	raw := mail.NewMessage()
	raw.SetHeader("From", msg.From)
	raw.SetHeader("To", msg.To...)
	raw.SetHeader("Subject", msg.Subject)
	// SetBody sets the Content-Type. Setting it as a header too would add a
	// second top-level Content-Type, which hides attachments from readers.
	raw.SetBody("text/html", msg.Body)
	for _, attachment := range msg.Attachments {
		raw.Attach(attachment)
	}
	return raw, nil
}

// Send sends one message and closes its SMTP connection.
func (m *Mailer) Send(ctx context.Context, msg Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := m.message(msg)
	if err != nil {
		return err
	}
	// gomail handles envelope address parsing and MIME formatting. Keep the
	// underlying SMTP error because mail.Send formats it without wrapping it.
	var sendErr error
	err = mail.Send(mail.SendFunc(func(from string, to []string, contents io.WriterTo) error {
		sendErr = m.withSMTP(ctx, func(client *smtp.Client) error {
			if err := m.authenticate(client); err != nil {
				return err
			}
			return sendSMTP(client, from, to, contents)
		})
		return sendErr
	}), raw)
	if sendErr != nil {
		return sendErr
	}
	return err
}
