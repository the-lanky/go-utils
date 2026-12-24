package gomail

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMessageHasOneContentType guards against a second top-level
// Content-Type header: mail readers use the first one, so a text/html
// header ahead of multipart/mixed hid every attachment.
func TestMessageHasOneContentType(t *testing.T) {
	attachment := filepath.Join(t.TempDir(), "report.txt")
	if err := os.WriteFile(attachment, []byte("numbers"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Mailer{conf: GoMailConfig{From: "from@example.com"}}
	tests := map[string]struct {
		attachments []string
		want        string
	}{
		"html only":       {want: "text/html"},
		"with attachment": {attachments: []string{attachment}, want: "multipart/mixed"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			raw, err := m.message(Message{
				Subject: "Report", Body: "<p>hi</p>", To: []string{"to@example.com"}, Attachments: tc.attachments,
			})
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := mail.ReadMessage(bytes.NewReader(raw.data))
			if err != nil {
				t.Fatal(err)
			}
			values := parsed.Header["Content-Type"]
			if len(values) != 1 {
				t.Fatalf("want one Content-Type header, got %q", values)
			}
			mediaType, _, err := mime.ParseMediaType(values[0])
			if err != nil || mediaType != tc.want {
				t.Fatalf("Content-Type = %q (%v), want %s", values[0], err, tc.want)
			}
		})
	}
}

func TestMessageFormat(t *testing.T) {
	dir := t.TempDir()
	report := filepath.Join(dir, "Laporan Q4.pdf")
	content := bytes.Repeat([]byte("0123456789"), 20) // longer than one base64 line
	if err := os.WriteFile(report, content, 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Mailer{conf: GoMailConfig{From: "Toko Ñandú <no-reply@example.com>"}}
	out, err := m.message(Message{
		Subject:     "Pesanan ✓ dikirim",
		Body:        "<p>Terima kasih, " + strings.Repeat("sekali ", 20) + "</p>",
		To:          []string{"Ada <ada@example.com>", "bob@example.com"},
		Attachments: []string{report},
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.from != "no-reply@example.com" || strings.Join(out.to, ",") != "ada@example.com,bob@example.com" {
		t.Fatalf("envelope = %q -> %q", out.from, out.to)
	}
	for _, line := range strings.Split(string(out.data), "\r\n") {
		if len(line) > 78 {
			t.Fatalf("line longer than 78 characters: %q", line)
		}
	}

	parsed, err := mail.ReadMessage(bytes.NewReader(out.data))
	if err != nil {
		t.Fatal(err)
	}
	dec := new(mime.WordDecoder)
	subject, err := dec.DecodeHeader(parsed.Header.Get("Subject"))
	if err != nil || subject != "Pesanan ✓ dikirim" {
		t.Fatalf("Subject = %q (%v)", subject, err)
	}
	from, err := parsed.Header.AddressList("From")
	if err != nil || from[0].Name != "Toko Ñandú" || from[0].Address != "no-reply@example.com" {
		t.Fatalf("From = %v (%v)", from, err)
	}
	to, err := parsed.Header.AddressList("To")
	if err != nil || len(to) != 2 || to[0].Name != "Ada" || to[1].Address != "bob@example.com" {
		t.Fatalf("To = %v (%v)", to, err)
	}
	if _, err := parsed.Header.Date(); err != nil {
		t.Fatalf("Date: %v", err)
	}

	_, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	r := multipart.NewReader(parsed.Body, params["boundary"])
	html, err := r.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	// multipart.Reader decodes quoted-printable parts itself.
	body, _ := io.ReadAll(html)
	if !strings.HasPrefix(string(body), "<p>Terima kasih, sekali") {
		t.Fatalf("HTML part = %q", body)
	}
	att, err := r.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if att.FileName() != "Laporan Q4.pdf" {
		t.Fatalf("attachment name = %q", att.FileName())
	}
	if ct := att.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/pdf") {
		t.Fatalf("attachment Content-Type = %q", ct)
	}
	encoded, _ := io.ReadAll(att)
	decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(encoded), "\r\n", ""))
	if err != nil || !bytes.Equal(decoded, content) {
		t.Fatalf("attachment content does not round-trip (%v)", err)
	}
	if _, err := r.NextPart(); err != io.EOF {
		t.Fatalf("want two parts, got more (%v)", err)
	}
}

func TestMessageRejectsBadInput(t *testing.T) {
	m := &Mailer{conf: GoMailConfig{From: "from@example.com"}}
	tests := map[string]struct {
		msg  Message
		want string
	}{
		"bad recipient":      {Message{To: []string{"not an address"}}, "invalid To address"},
		"bad sender":         {Message{From: "nope", To: []string{"a@example.com"}}, "invalid From address"},
		"missing attachment": {Message{To: []string{"a@example.com"}, Attachments: []string{filepath.Join(t.TempDir(), "gone.pdf")}}, "attachment"},
		"header injection":   {Message{To: []string{"a@example.com\r\nBcc: x@example.com"}}, "invalid To address"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := m.message(tc.msg); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want an error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestSubjectCannotInjectHeaders(t *testing.T) {
	m := &Mailer{conf: GoMailConfig{From: "from@example.com"}}
	out, err := m.message(Message{Subject: "Hi\r\nBcc: x@example.com", To: []string{"a@example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := mail.ReadMessage(bytes.NewReader(out.data))
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Header.Get("Bcc") != "" {
		t.Fatal("a CRLF in the subject must not start a new header")
	}
}

// partTree describes a MIME entity as "type[child,child]" for comparison.
func partTree(t *testing.T, header textproto.MIMEHeader, body io.Reader) string {
	t.Helper()
	mediaType, params, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(mediaType, "multipart/") {
		if id := header.Get("Content-Id"); id != "" {
			return mediaType + id
		}
		return mediaType
	}
	r := multipart.NewReader(body, params["boundary"])
	var children []string
	for {
		part, err := r.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		children = append(children, partTree(t, part.Header, part))
	}
	return mediaType + "[" + strings.Join(children, ",") + "]"
}

func TestMessageStructure(t *testing.T) {
	dir := t.TempDir()
	logo := filepath.Join(dir, "logo.png")
	report := filepath.Join(dir, "report.pdf")
	for _, f := range []string{logo, report} {
		if err := os.WriteFile(f, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := &Mailer{conf: GoMailConfig{From: "from@example.com"}}
	to := []string{"to@example.com"}
	tests := map[string]struct {
		msg  Message
		want string
	}{
		"html":             {Message{To: to}, "text/html"},
		"text":             {Message{To: to, Text: "hi"}, "multipart/alternative[text/plain,text/html]"},
		"inline":           {Message{To: to, Inline: []string{logo}}, "multipart/related[text/html,image/png<logo.png>]"},
		"attachment":       {Message{To: to, Attachments: []string{report}}, "multipart/mixed[text/html,application/pdf]"},
		"text and inline":  {Message{To: to, Text: "hi", Inline: []string{logo}}, "multipart/alternative[text/plain,multipart/related[text/html,image/png<logo.png>]]"},
		"everything":       {Message{To: to, Text: "hi", Inline: []string{logo}, Attachments: []string{report}}, "multipart/mixed[multipart/alternative[text/plain,multipart/related[text/html,image/png<logo.png>]],application/pdf]"},
		"text, attachment": {Message{To: to, Text: "hi", Attachments: []string{report}}, "multipart/mixed[multipart/alternative[text/plain,text/html],application/pdf]"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			out, err := m.message(tc.msg)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := mail.ReadMessage(bytes.NewReader(out.data))
			if err != nil {
				t.Fatal(err)
			}
			if got := partTree(t, textproto.MIMEHeader(parsed.Header), parsed.Body); got != tc.want {
				t.Fatalf("structure = %s\n          want %s", got, tc.want)
			}
		})
	}
}

func TestMessageRecipients(t *testing.T) {
	m := &Mailer{conf: GoMailConfig{From: "from@example.com"}}
	out, err := m.message(Message{
		To:      []string{"Ada <ada@example.com>"},
		Cc:      []string{"Bob <bob@example.com>"},
		Bcc:     []string{"audit@example.com"},
		ReplyTo: "Support <support@example.com>",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(out.to, ","); got != "ada@example.com,bob@example.com,audit@example.com" {
		t.Fatalf("envelope recipients = %s", got)
	}
	if bytes.Contains(out.data, []byte("audit@example.com")) || bytes.Contains(bytes.ToLower(out.data), []byte("bcc")) {
		t.Fatal("Bcc must not appear in the message")
	}
	parsed, err := mail.ReadMessage(bytes.NewReader(out.data))
	if err != nil {
		t.Fatal(err)
	}
	for header, want := range map[string]string{"Cc": "bob@example.com", "Reply-To": "support@example.com"} {
		list, err := parsed.Header.AddressList(header)
		if err != nil || len(list) != 1 || list[0].Address != want {
			t.Fatalf("%s = %v (%v), want %s", header, list, err, want)
		}
	}

	// Bcc alone is enough; the message then has no To header.
	out, err = m.message(Message{Bcc: []string{"a@example.com", "b@example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(out.to, ",") != "a@example.com,b@example.com" || bytes.Contains(out.data, []byte("\r\nTo:")) {
		t.Fatalf("Bcc-only message: envelope %q, data %q", out.to, out.data)
	}
}

func TestMessageRejectsBadNewFields(t *testing.T) {
	dir := t.TempDir()
	spaced := filepath.Join(dir, "my logo.png")
	if err := os.WriteFile(spaced, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Mailer{conf: GoMailConfig{From: "from@example.com"}}
	to := []string{"to@example.com"}
	tests := map[string]struct {
		msg  Message
		want string
	}{
		"bad cc":             {Message{To: to, Cc: []string{"nope"}}, "invalid Cc address"},
		"bad bcc":            {Message{To: to, Bcc: []string{"nope"}}, "invalid Bcc address"},
		"bad reply-to":       {Message{To: to, ReplyTo: "nope"}, "invalid ReplyTo address"},
		"missing inline":     {Message{To: to, Inline: []string{filepath.Join(dir, "gone.png")}}, "inline image"},
		"inline name spaces": {Message{To: to, Inline: []string{spaced}}, "Content-ID"},
		"no recipients":      {Message{}, "no recipients"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := m.message(tc.msg); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want an error containing %q, got %v", tc.want, err)
			}
		})
	}
}
