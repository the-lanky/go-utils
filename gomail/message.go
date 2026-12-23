package gomail

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// outgoing is a formatted message with its SMTP envelope.
type outgoing struct {
	from string   // envelope sender (MAIL FROM)
	to   []string // envelope recipients (RCPT TO)
	data []byte   // the RFC 5322 message sent after DATA
}

// message checks msg, fills in the default sender and formats it as MIME.
// Attachments are read here, so a missing file fails before any connection
// is opened.
func (m *Mailer) message(msg Message) (*outgoing, error) {
	if msg.From == "" {
		msg.From = m.conf.From
	}
	if msg.From == "" {
		return nil, errors.New("gomail: no sender, set From on the email or in GoMailConfig")
	}
	if len(msg.To) == 0 {
		return nil, errors.New("gomail: no recipients")
	}
	from, err := parseAddress("From", msg.From)
	if err != nil {
		return nil, err
	}
	out := &outgoing{from: from.Address}
	to := make([]string, 0, len(msg.To))
	for _, raw := range msg.To {
		addr, err := parseAddress("To", raw)
		if err != nil {
			return nil, err
		}
		out.to = append(out.to, addr.Address)
		to = append(to, addr.String())
	}

	var buf bytes.Buffer
	writeHeader(&buf, "Mime-Version", "1.0")
	writeHeader(&buf, "Date", time.Now().Format(time.RFC1123Z))
	writeHeader(&buf, "From", from.String())
	// Fold the recipient list so the line stays short however many there are.
	writeHeader(&buf, "To", strings.Join(to, ",\r\n "))
	writeHeader(&buf, "Subject", mime.QEncoding.Encode("utf-8", msg.Subject))

	if len(msg.Attachments) == 0 {
		writeHeader(&buf, "Content-Type", "text/html; charset=UTF-8")
		writeHeader(&buf, "Content-Transfer-Encoding", "quoted-printable")
		buf.WriteString("\r\n")
		if err := writeQuotedPrintable(&buf, msg.Body); err != nil {
			return nil, err
		}
		out.data = buf.Bytes()
		return out, nil
	}

	var body bytes.Buffer
	parts := multipart.NewWriter(&body)
	// The boundary is hex, so it needs no quoting; folding keeps the line short.
	writeHeader(&buf, "Content-Type", "multipart/mixed;\r\n boundary="+parts.Boundary())
	buf.WriteString("\r\n")

	w, err := parts.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"text/html; charset=UTF-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return nil, err
	}
	if err := writeQuotedPrintable(w, msg.Body); err != nil {
		return nil, err
	}
	for _, path := range msg.Attachments {
		if err := writeAttachment(parts, path); err != nil {
			return nil, err
		}
	}
	if err := parts.Close(); err != nil {
		return nil, err
	}
	buf.Write(body.Bytes())
	out.data = buf.Bytes()
	return out, nil
}

func parseAddress(field, raw string) (*mail.Address, error) {
	addr, err := mail.ParseAddress(raw)
	if err != nil {
		return nil, fmt.Errorf("gomail: invalid %s address %q: %w", field, raw, err)
	}
	return addr, nil
}

func writeHeader(buf *bytes.Buffer, name, value string) {
	buf.WriteString(name)
	buf.WriteString(": ")
	buf.WriteString(value)
	buf.WriteString("\r\n")
}

func writeQuotedPrintable(w io.Writer, text string) error {
	qp := quotedprintable.NewWriter(w)
	if _, err := io.WriteString(qp, text); err != nil {
		return err
	}
	return qp.Close()
}

// writeAttachment adds the file at path as a base64 part named after the
// file. The content type comes from the extension.
func writeAttachment(parts *multipart.Writer, path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("gomail: attachment: %w", err)
	}
	name := filepath.Base(path)
	mediaType, params, err := mime.ParseMediaType(mime.TypeByExtension(filepath.Ext(name)))
	if err != nil {
		mediaType, params = "application/octet-stream", map[string]string{}
	}
	params["name"] = name
	w, err := parts.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {mime.FormatMediaType(mediaType, params)},
		"Content-Disposition":       {mime.FormatMediaType("attachment", map[string]string{"filename": name})},
		"Content-Transfer-Encoding": {"base64"},
	})
	if err != nil {
		return err
	}
	return writeBase64(w, content)
}

// writeBase64 writes content as base64 in lines of 76 characters (RFC 2045).
func writeBase64(w io.Writer, content []byte) error {
	encoded := base64.StdEncoding.EncodeToString(content)
	for len(encoded) > 76 {
		if _, err := io.WriteString(w, encoded[:76]+"\r\n"); err != nil {
			return err
		}
		encoded = encoded[76:]
	}
	// The multipart writer starts the next boundary on a new line.
	_, err := io.WriteString(w, encoded)
	return err
}
