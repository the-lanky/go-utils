package gomail

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestMailerPingAndSend(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "welcome.html"), []byte("<b>Hello {{.}}</b>"), 0600); err != nil {
		t.Fatal(err)
	}
	delivered := make(chan string, 1)
	serverErr := make(chan error, 1)
	go func() {
		for range 2 {
			conn, err := ln.Accept()
			if err != nil {
				serverErr <- err
				return
			}
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			err = serveSMTP(conn, delivered)
			_ = conn.Close()
			if err != nil {
				serverErr <- err
				return
			}
		}
		serverErr <- nil
	}()

	cfg := GoMailConfig{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, From: "from@example.com", RootTemplate: dir}
	m, err := Open(cfg, WithLogger(zap.NewNop()))
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	body, err := m.RenderTemplate("welcome.html", "Ada")
	if err != nil {
		t.Fatal(err)
	}
	err = m.Send(ctx, Message{To: []string{"Ada <ada@example.com>"}, Subject: "Welcome", Body: body})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
	email := <-delivered
	if !strings.Contains(email, "Subject: Welcome") || !strings.Contains(email, "<b>Hello Ada</b>") {
		t.Fatalf("message = %q", email)
	}
}

func serveSMTP(conn net.Conn, delivered chan<- string) error {
	if _, err := io.WriteString(conn, "220 localhost SMTP\r\n"); err != nil {
		return err
	}
	reader := textproto.NewReader(bufio.NewReader(conn))
	for {
		line, err := reader.ReadLine()
		if err != nil {
			return err
		}
		response := "250 OK\r\n"
		switch {
		case strings.HasPrefix(line, "EHLO "), line == "NOOP":
		case strings.HasPrefix(line, "MAIL FROM:<from@example.com>"):
		case line == "RCPT TO:<ada@example.com>":
		case line == "DATA":
			if _, err := io.WriteString(conn, "354 Start mail\r\n"); err != nil {
				return err
			}
			data, err := reader.ReadDotBytes()
			if err != nil {
				return err
			}
			delivered <- string(data)
		case line == "QUIT":
			_, err := io.WriteString(conn, "221 Bye\r\n")
			return err
		default:
			return fmt.Errorf("unexpected SMTP command %q", line)
		}
		if _, err := io.WriteString(conn, response); err != nil {
			return err
		}
	}
}

func TestMailerCancelsWhileWaitingForGreeting(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			defer conn.Close()
			cancel()
			_, _ = io.Copy(io.Discard, conn)
		}
	}()
	m, err := Open(GoMailConfig{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port},
		WithLogger(zap.NewNop()), WithTimeout(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Ping(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Ping returned %v, want cancellation", err)
	}
}
