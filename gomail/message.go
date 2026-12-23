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
	to   []string // envelope recipients (RCPT TO): To, Cc and Bcc
	data []byte   // the RFC 5322 message sent after DATA
}

// entity is one MIME part: its headers and its encoded body.
type entity struct {
	header textproto.MIMEHeader
	body   []byte
}

// message checks msg, fills in the default sender and formats it as MIME.
// Attachments and inline images are read here, so a missing file fails
// before any connection is opened.
//
// The structure depends on what msg holds, from a single text/html part up to
//
//	multipart/mixed
//	├── multipart/alternative   (when Text is set)
//	│   ├── text/plain
//	│   └── multipart/related   (when Inline is set)
//	│       ├── text/html
//	│       └── inline images
//	└── attachments
func (m *Mailer) message(msg Message) (*outgoing, error) {
	if msg.From == "" {
		msg.From = m.conf.From
	}
	if msg.From == "" {
		return nil, errors.New("gomail: no sender, set From on the email or in GoMailConfig")
	}
	if len(msg.To)+len(msg.Cc)+len(msg.Bcc) == 0 {
		return nil, errors.New("gomail: no recipients")
	}
	from, err := parseAddress("From", msg.From)
	if err != nil {
		return nil, err
	}
	out := &outgoing{from: from.Address}
	to, err := out.addRecipients("To", msg.To)
	if err != nil {
		return nil, err
	}
	cc, err := out.addRecipients("Cc", msg.Cc)
	if err != nil {
		return nil, err
	}
	// Bcc goes on the envelope only.
	if _, err := out.addRecipients("Bcc", msg.Bcc); err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	writeHeader(&buf, "Mime-Version", "1.0")
	writeHeader(&buf, "Date", time.Now().Format(time.RFC1123Z))
	writeHeader(&buf, "From", from.String())
	if len(to) > 0 {
		// Fold the list so the line stays short however many there are.
		writeHeader(&buf, "To", strings.Join(to, ",\r\n "))
	}
	if len(cc) > 0 {
		writeHeader(&buf, "Cc", strings.Join(cc, ",\r\n "))
	}
	if msg.ReplyTo != "" {
		replyTo, err := parseAddress("ReplyTo", msg.ReplyTo)
		if err != nil {
			return nil, err
		}
		writeHeader(&buf, "Reply-To", replyTo.String())
	}
	writeHeader(&buf, "Subject", mime.QEncoding.Encode("utf-8", msg.Subject))

	top, err := messageBody(msg)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"Content-Type", "Content-Transfer-Encoding"} {
		if value := top.header.Get(name); value != "" {
			writeHeader(&buf, name, value)
		}
	}
	buf.WriteString("\r\n")
	buf.Write(top.body)
	out.data = buf.Bytes()
	return out, nil
}

// addRecipients parses addrs, adds them to the envelope, and returns them
// formatted for a header.
func (out *outgoing) addRecipients(field string, addrs []string) ([]string, error) {
	formatted := make([]string, 0, len(addrs))
	for _, raw := range addrs {
		addr, err := parseAddress(field, raw)
		if err != nil {
			return nil, err
		}
		out.to = append(out.to, addr.Address)
		formatted = append(formatted, addr.String())
	}
	return formatted, nil
}

func messageBody(msg Message) (entity, error) {
	body, err := textEntity("text/html", msg.Body)
	if err != nil {
		return entity{}, err
	}
	if len(msg.Inline) > 0 {
		parts := []entity{body}
		for _, path := range msg.Inline {
			image, err := inlineEntity(path)
			if err != nil {
				return entity{}, err
			}
			parts = append(parts, image)
		}
		if body, err = multipartEntity("multipart/related", parts); err != nil {
			return entity{}, err
		}
	}
	if msg.Text != "" {
		text, err := textEntity("text/plain", msg.Text)
		if err != nil {
			return entity{}, err
		}
		// Clients show the last part they can display, so HTML goes last.
		if body, err = multipartEntity("multipart/alternative", []entity{text, body}); err != nil {
			return entity{}, err
		}
	}
	if len(msg.Attachments) > 0 {
		parts := []entity{body}
		for _, path := range msg.Attachments {
			file, err := attachmentEntity(path)
			if err != nil {
				return entity{}, err
			}
			parts = append(parts, file)
		}
		if body, err = multipartEntity("multipart/mixed", parts); err != nil {
			return entity{}, err
		}
	}
	return body, nil
}

func textEntity(mediaType, text string) (entity, error) {
	var buf bytes.Buffer
	qp := quotedprintable.NewWriter(&buf)
	if _, err := io.WriteString(qp, text); err != nil {
		return entity{}, err
	}
	if err := qp.Close(); err != nil {
		return entity{}, err
	}
	return entity{
		header: textproto.MIMEHeader{
			"Content-Type":              {mediaType + "; charset=UTF-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		},
		body: buf.Bytes(),
	}, nil
}

func multipartEntity(mediaType string, parts []entity) (entity, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, part := range parts {
		pw, err := w.CreatePart(part.header)
		if err != nil {
			return entity{}, err
		}
		if _, err := pw.Write(part.body); err != nil {
			return entity{}, err
		}
	}
	if err := w.Close(); err != nil {
		return entity{}, err
	}
	return entity{
		// The boundary is hex, so it needs no quoting; folding keeps the line short.
		header: textproto.MIMEHeader{"Content-Type": {mediaType + ";\r\n boundary=" + w.Boundary()}},
		body:   buf.Bytes(),
	}, nil
}

// attachmentEntity reads the file at path into a base64 part named after
// the file. The content type comes from the extension.
func attachmentEntity(path string) (entity, error) {
	name, file, err := fileEntity("attachment", path)
	if err != nil {
		return entity{}, err
	}
	file.header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	return file, nil
}

// inlineEntity reads the image at path into a base64 part whose Content-ID
// is the file name, so the HTML can show it with src="cid:<file name>".
func inlineEntity(path string) (entity, error) {
	name, file, err := fileEntity("inline image", path)
	if err != nil {
		return entity{}, err
	}
	if !validContentID(name) {
		return entity{}, fmt.Errorf("gomail: inline image %q: the file name is its Content-ID, so use only letters, digits and . _ -", name)
	}
	file.header.Set("Content-ID", "<"+name+">")
	file.header.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": name}))
	return file, nil
}

func validContentID(name string) bool {
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return name != ""
}

func fileEntity(kind, path string) (string, entity, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", entity{}, fmt.Errorf("gomail: %s: %w", kind, err)
	}
	name := filepath.Base(path)
	mediaType, params, err := mime.ParseMediaType(mime.TypeByExtension(filepath.Ext(name)))
	if err != nil {
		mediaType, params = "application/octet-stream", map[string]string{}
	}
	params["name"] = name
	return name, entity{
		header: textproto.MIMEHeader{
			"Content-Type":              {mime.FormatMediaType(mediaType, params)},
			"Content-Transfer-Encoding": {"base64"},
		},
		body: encodeBase64(content),
	}, nil
}

// encodeBase64 encodes content in lines of 76 characters (RFC 2045). The
// last line has no line break: the multipart writer adds one before the
// next boundary.
func encodeBase64(content []byte) []byte {
	encoded := base64.StdEncoding.EncodeToString(content)
	var buf bytes.Buffer
	for len(encoded) > 76 {
		buf.WriteString(encoded[:76])
		buf.WriteString("\r\n")
		encoded = encoded[76:]
	}
	buf.WriteString(encoded)
	return buf.Bytes()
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
