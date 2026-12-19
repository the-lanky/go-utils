# gomail

Send SMTP messages and render HTML email templates.

`github.com/the-lanky/go-utils/v3/gomail`

```go
package example

import (
	"context"

	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/gomail"
)

func registerMailer(app *goapp.App, conf gomail.GoMailConfig) (*gomail.Mailer, error) {
	mailer, err := gomail.Open(conf, gomail.WithLogger(app.Logger()))
	if err != nil {
		return nil, err
	}
	app.Register("smtp", mailer)
	return mailer, nil
}

func sendWelcome(ctx context.Context, mailer *gomail.Mailer, email string, data any) error {
	body, err := mailer.RenderTemplate("welcome.html", data)
	if err != nil {
		return err
	}
	return mailer.Send(ctx, gomail.Message{
		Subject: "Welcome",
		To:      []string{email},
		Body:    body,
	})
}
```

Each operation opens and closes its own SMTP connection. `Ping` dials
and issues `NOOP`. SMTP uses STARTTLS when offered and implicit TLS
on port 465. `Send` supports PLAIN and CRAM-MD5 by default. Configure
another mechanism with `WithDialerOptions` and `smtp.Auth`. The legacy
`Init`, `NewEmail`, and `SendMail` API is deprecated.
