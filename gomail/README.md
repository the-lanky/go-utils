# gomail

Send SMTP messages and render HTML email templates.

`github.com/the-lanky/go-utils/v3/gomail`

```go
package example

import (
	"context"
	"time"

	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/gomail"
)

func setup(app *goapp.App) (*gomail.Mailer, error) {
	mailer, err := gomail.Open(gomail.GoMailConfig{
		Host: "smtp.example.com", Port: 587,
		Username: "apikey", Password: "secret",
		From:         "Orders <no-reply@example.com>", // used when Message.From is empty
		RootTemplate: "templates",                     // RenderTemplate reads templates/<name>
	}, gomail.WithLogger(app.Logger()), gomail.WithTimeout(15*time.Second))
	if err != nil {
		return nil, err
	}
	app.Register("smtp", mailer)
	return mailer, nil
}

func sendWelcome(ctx context.Context, mailer *gomail.Mailer, email, name string) error {
	body, err := mailer.RenderTemplate("welcome.html", map[string]string{"Name": name})
	if err != nil {
		return err
	}
	return mailer.Send(ctx, gomail.Message{
		Subject:     "Welcome",
		To:          []string{email},
		Body:        body, // HTML
		Attachments: []string{"terms.pdf"},
	})
}
```

## Config

| Field | Key | Meaning |
|---|---|---|
| `Host`, `Port` | `host`, `port` | SMTP server; both required |
| `Username`, `Password` | `username`, `password` | SMTP credentials |
| `From` | `from` | default sender when a `Message` has no `From` |
| `RootTemplate` | `rootTemplate` | directory `RenderTemplate` reads from |

| Option | Effect |
|---|---|
| `WithLogger(log)` | logger for SMTP operations |
| `WithTimeout(d)` | limit for each operation (default 10s; `0` uses only ctx) |
| `WithDialerOptions(func(*mail.Dialer))` | adjust the gomail dialer, for example `Auth` or `TLSConfig` |

## Sending

- `Send(ctx, Message{Subject, To, From, Body, Attachments})` sends an HTML
  `Body`. `Attachments` are file paths. A message needs at least one
  recipient and a sender (its own `From` or the config's).
- `RenderTemplate(name, data)` renders `RootTemplate/name` with `data`.
- Each operation opens and closes its own SMTP connection, so the mailer is
  safe for concurrent use. SMTP uses STARTTLS when the server offers it and
  implicit TLS on port 465. Authentication uses CRAM-MD5 when the server
  offers it, otherwise PLAIN; set another `smtp.Auth` with `WithDialerOptions`.

> **Warning:** `RenderTemplate` uses `text/template`, which does **not**
> HTML-escape values. Escape user-supplied data yourself (for example with
> `html.EscapeString`) before passing it in, or a name like
> `<a href=...>` ends up as live HTML in the email.

## Lifecycle

`Ping` dials the server and sends `NOOP`. `Close` has nothing to release,
since no connection stays open. `Dialer()` returns a copy of the gomail
dialer.

## Deprecated

`Init`, `NewEmail`, `SendMailOption.LoadTemplate` and `SendMail` still work.
Use `Open`, `Message`, `RenderTemplate` and `Mailer.Send` instead.
