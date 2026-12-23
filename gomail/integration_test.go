package gomail

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

// Integration tests send real mail to Mailpit and read it back through
// Mailpit's HTTP API:
//
//	docker run --rm -d -p 127.0.0.1:51025:1025 -p 127.0.0.1:58025:8025 axllent/mailpit
//	GOMAIL_TEST_SMTP=127.0.0.1:51025 GOMAIL_TEST_MAILPIT=http://127.0.0.1:58025 go test ./gomail/
//
// GOMAIL_TEST_MAILPIT defaults to port 8025 on the SMTP host.
type mailpit struct {
	t   *testing.T
	api string
}

func openMailpit(t *testing.T, opts ...Option) (*Mailer, mailpit) {
	t.Helper()
	addr := os.Getenv("GOMAIL_TEST_SMTP")
	if addr == "" {
		t.Skip("GOMAIL_TEST_SMTP not set")
	}
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("GOMAIL_TEST_SMTP: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("GOMAIL_TEST_SMTP port: %v", err)
	}
	api := os.Getenv("GOMAIL_TEST_MAILPIT")
	if api == "" {
		api = "http://" + net.JoinHostPort(host, "8025")
	}
	opts = append([]Option{WithLogger(zap.NewNop())}, opts...)
	m, err := Open(GoMailConfig{Host: host, Port: port, From: "sender@example.com"}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return m, mailpit{t: t, api: strings.TrimRight(api, "/")}
}

type mailpitAddress struct {
	Name    string
	Address string
}

type mailpitMessage struct {
	ID          string
	Subject     string
	From        mailpitAddress
	To          []mailpitAddress
	HTML        string
	Attachments []struct {
		FileName string
	}
}

// find waits for the message with this subject, returns it, and deletes it
// from Mailpit when the test ends.
func (p mailpit) find(subject string) mailpitMessage {
	p.t.Helper()
	query := p.api + "/api/v1/search?query=" + url.QueryEscape(fmt.Sprintf("subject:%q", subject))
	var search struct {
		Messages []struct{ ID string }
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		p.getJSON(query, &search)
		if len(search.Messages) > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(search.Messages) != 1 {
		p.t.Fatalf("want 1 message with subject %q in Mailpit, found %d", subject, len(search.Messages))
	}
	id := search.Messages[0].ID
	p.t.Cleanup(func() {
		body, _ := json.Marshal(map[string][]string{"IDs": {id}})
		req, err := http.NewRequest(http.MethodDelete, p.api+"/api/v1/messages", bytes.NewReader(body))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			if resp, err := http.DefaultClient.Do(req); err == nil {
				resp.Body.Close()
			}
		}
	})
	var msg mailpitMessage
	p.getJSON(p.api+"/api/v1/message/"+id, &msg)
	return msg
}

func (p mailpit) getJSON(target string, v any) {
	p.t.Helper()
	resp, err := http.Get(target)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		p.t.Fatalf("GET %s: status %d", target, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		p.t.Fatalf("GET %s: %v", target, err)
	}
}

func uniqueSubject(t *testing.T) string {
	return fmt.Sprintf("%s %d", t.Name(), time.Now().UnixNano())
}

func TestIntegrationPing(t *testing.T) {
	m, _ := openMailpit(t)
	if err := m.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestIntegrationSendWithAttachment(t *testing.T) {
	m, box := openMailpit(t)
	attachment := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(attachment, []byte("quarterly numbers"), 0o600); err != nil {
		t.Fatal(err)
	}
	subject := uniqueSubject(t)
	err := m.Send(context.Background(), Message{
		Subject:     subject,
		Body:        "<p>See the <b>attached</b> report.</p>",
		To:          []string{"first@example.com", "second@example.com"},
		Attachments: []string{attachment},
	})
	if err != nil {
		t.Fatal(err)
	}

	msg := box.find(subject)
	if msg.From.Address != "sender@example.com" {
		t.Fatalf("From = %q, want the GoMailConfig sender", msg.From.Address)
	}
	var to []string
	for _, a := range msg.To {
		to = append(to, a.Address)
	}
	if strings.Join(to, ",") != "first@example.com,second@example.com" {
		t.Fatalf("To = %v", to)
	}
	if !strings.Contains(msg.HTML, "<p>See the <b>attached</b> report.</p>") {
		t.Fatalf("HTML body = %q", msg.HTML)
	}
	if len(msg.Attachments) != 1 || msg.Attachments[0].FileName != "report.txt" {
		t.Fatalf("Attachments = %+v, want report.txt", msg.Attachments)
	}
}

func TestIntegrationSendRenderedTemplate(t *testing.T) {
	m, box := openMailpit(t,
		WithTemplateFS(os.DirFS("testdata/templates")),
		WithTemplateLayouts("layouts/*.html"),
		WithTemplateFuncs(template.FuncMap{"upper": strings.ToUpper}),
	)
	body, err := m.RenderHTMLTemplate("welcome.html", map[string]string{"Name": "<script>x</script>"})
	if err != nil {
		t.Fatal(err)
	}
	subject := uniqueSubject(t)
	if err := m.Send(context.Background(), Message{Subject: subject, Body: body, To: []string{"user@example.com"}}); err != nil {
		t.Fatal(err)
	}

	msg := box.find(subject)
	if !strings.Contains(msg.HTML, "<h1>Welcome</h1>") || !strings.Contains(msg.HTML, "&lt;SCRIPT&gt;X&lt;/SCRIPT&gt;") {
		t.Fatalf("HTML body should hold the layout and the escaped value, got %q", msg.HTML)
	}
	if strings.Contains(msg.HTML, "<SCRIPT>") {
		t.Fatalf("HTML body holds an unescaped value: %q", msg.HTML)
	}
}

// The deprecated Init and SendMail now send through the same path as
// Mailer.Send.
func TestIntegrationLegacySendMail(t *testing.T) {
	m, box := openMailpit(t)
	previous := defaultMailer.Load()
	t.Cleanup(func() { defaultMailer.Store(previous) })
	Init(GoMailConfig{Host: m.host, Port: m.port})

	subject := "Pesanan ✓ " + uniqueSubject(t)
	email := NewEmail(subject, []string{"Ada Lovelace <ada@example.com>"}, "Toko Ñandú <shop@example.com>", nil)
	if err := email.SendMail("<p>legacy</p>"); err != nil {
		t.Fatal(err)
	}

	msg := box.find(subject)
	if msg.Subject != subject {
		t.Fatalf("Subject = %q, want %q", msg.Subject, subject)
	}
	if msg.From.Address != "shop@example.com" || msg.From.Name != "Toko Ñandú" {
		t.Fatalf("From = %+v", msg.From)
	}
	if len(msg.To) != 1 || msg.To[0].Address != "ada@example.com" || msg.To[0].Name != "Ada Lovelace" {
		t.Fatalf("To = %+v", msg.To)
	}
	if !strings.Contains(msg.HTML, "<p>legacy</p>") {
		t.Fatalf("HTML body = %q", msg.HTML)
	}
}
