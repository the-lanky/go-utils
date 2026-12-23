package gomail

import (
	"bytes"
	"mime"
	"net/mail"
	"os"
	"path/filepath"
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
			var buf bytes.Buffer
			if _, err := raw.WriteTo(&buf); err != nil {
				t.Fatal(err)
			}
			parsed, err := mail.ReadMessage(&buf)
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
