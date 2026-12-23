package gomail

import (
	"crypto/tls"
	"net/smtp"
	"testing"

	"go.uber.org/zap"
	mail "gopkg.in/gomail.v2"
)

func TestSSLDefaultsToPort465(t *testing.T) {
	for port, want := range map[int]bool{465: true, 587: false, 25: false} {
		m, err := Open(GoMailConfig{Host: "smtp.example.com", Port: port}, WithLogger(zap.NewNop()))
		if err != nil {
			t.Fatal(err)
		}
		if m.smtp.SSL != want {
			t.Fatalf("port %d: SSL = %v, want %v", port, m.smtp.SSL, want)
		}
	}
}

func TestWithSMTPOptions(t *testing.T) {
	auth := smtp.PlainAuth("", "u", "p", "smtp.example.com")
	tlsConfig := &tls.Config{ServerName: "mail.example.com"}
	m, err := Open(GoMailConfig{Host: "smtp.example.com", Port: 465}, WithLogger(zap.NewNop()),
		WithSMTPOptions(func(o *SMTPOptions) {
			o.SSL = false
			o.Auth = auth
			o.TLSConfig = tlsConfig
			o.LocalName = "app.internal"
		}))
	if err != nil {
		t.Fatal(err)
	}
	if m.smtp.SSL || m.smtp.Auth != auth || m.smtp.LocalName != "app.internal" {
		t.Fatalf("SMTPOptions not applied: %+v", m.smtp)
	}
	if m.smtp.TLSConfig == tlsConfig || m.smtp.TLSConfig.ServerName != "mail.example.com" {
		t.Fatal("Open must keep its own copy of TLSConfig")
	}
}

// WithDialerOptions and Dialer are deprecated but must keep working.
func TestDeprecatedDialerOptions(t *testing.T) {
	auth := smtp.PlainAuth("", "u", "p", "smtp.example.com")
	m, err := Open(GoMailConfig{Host: "smtp.example.com", Port: 587, Username: "user", Password: "pass"},
		WithLogger(zap.NewNop()),
		WithDialerOptions(func(d *mail.Dialer) {
			if d.Host != "smtp.example.com" || d.Port != 587 || d.Username != "user" || d.Password != "pass" || d.SSL {
				t.Errorf("dialer does not reflect the config: %+v", d)
			}
			d.Host = "relay.example.com"
			d.SSL = true
			d.Auth = auth
			d.LocalName = "app.internal"
			d.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS13}
		}))
	if err != nil {
		t.Fatal(err)
	}
	if m.host != "relay.example.com" || !m.smtp.SSL || m.smtp.Auth != auth || m.smtp.LocalName != "app.internal" {
		t.Fatalf("dialer changes not applied: host %q, %+v", m.host, m.smtp)
	}

	d := m.Dialer()
	if d.Host != "relay.example.com" || d.Port != 587 || d.Username != "user" || !d.SSL || d.Auth != auth {
		t.Fatalf("Dialer() = %+v", d)
	}
	d.TLSConfig.MinVersion = tls.VersionTLS12
	if m.smtp.TLSConfig.MinVersion != tls.VersionTLS13 {
		t.Fatal("Dialer() must return a copy of TLSConfig")
	}
}
