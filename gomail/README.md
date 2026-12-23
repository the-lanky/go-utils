# gomail

Send SMTP messages and render HTML email templates, escaped for HTML.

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
		RootTemplate: "templates",                     // RenderHTMLTemplate reads templates/<name>
	}, gomail.WithLogger(app.Logger()), gomail.WithTimeout(15*time.Second))
	if err != nil {
		return nil, err
	}
	app.Register("smtp", mailer)
	return mailer, nil
}

func sendWelcome(ctx context.Context, mailer *gomail.Mailer, email, name string) error {
	body, err := mailer.RenderHTMLTemplate("welcome.html", map[string]string{"Name": name})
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
| `RootTemplate` | `rootTemplate` | template directory on disk, or a directory inside the `WithTemplateFS` file system |

| Option | Effect |
|---|---|
| `WithLogger(log)` | logger for SMTP operations |
| `WithTimeout(d)` | limit for each operation (default 10s; `0` uses only ctx) |
| `WithSMTPOptions(func(*SMTPOptions))` | connection settings: `TLSConfig`, `SSL` (implicit TLS, default on port 465), `Auth`, `LocalName` |
| `WithTemplateFS(fsys)` | read templates from an `fs.FS`, such as an `embed.FS`, instead of the disk |
| `WithTemplateLayouts(globs...)` | layout and partial files parsed with every template |
| `WithTemplateFuncs(funcs)` | functions templates can call |
| `WithTemplateCache()` | parse each template once and reuse it (off by default) |

## Sending

- `Send(ctx, Message{...})` sends an HTML `Body`. A message needs a sender
  (its own `From` or the config's) and at least one recipient in `To`, `Cc`
  or `Bcc`.

| `Message` field | Meaning |
|---|---|
| `Subject`, `Body` | subject line and HTML body |
| `From` | sender; `GoMailConfig.From` when empty |
| `To`, `Cc` | recipients shown in the headers |
| `Bcc` | recipients who get the message but never appear in it |
| `ReplyTo` | where replies go, when not to `From` |
| `Text` | optional plain-text version of `Body`; clients show the one they prefer |
| `Attachments` | paths of files to attach |
| `Inline` | paths of images shown inside `Body`, referenced as `cid:<file name>` |

```go
err := mailer.Send(ctx, gomail.Message{
	Subject: "Your order has shipped",
	To:      []string{"Ada <ada@example.com>"},
	Bcc:     []string{"orders-archive@example.com"},
	ReplyTo: "Support <support@example.com>",
	Body:    `<img src="cid:logo.png"><p>Your order is on its way.</p>`,
	Text:    "Your order is on its way.",
	Inline:  []string{"assets/logo.png"}, // the file name is the cid
})
```

- An inline image's file name is its Content-ID, so it may use only
  letters, digits and `. _ -`.
- Each operation opens and closes its own SMTP connection, so the mailer is
  safe for concurrent use. SMTP uses STARTTLS when the server offers it and
  implicit TLS on port 465. Authentication uses CRAM-MD5 when the server
  offers it, otherwise PLAIN; set another `smtp.Auth` with `WithSMTPOptions`.
- Messages are built with the standard library: the subject and display
  names are encoded when they aren't ASCII, the body is quoted-printable
  HTML, and attachments are base64 with a content type taken from the file
  extension. An invalid address or a missing attachment fails before any
  connection is opened.

```go
mailer, err := gomail.Open(cfg, gomail.WithSMTPOptions(func(o *gomail.SMTPOptions) {
	o.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	o.LocalName = "orders.example.com"
}))
```

## Templates

`RenderHTMLTemplate(name, data)` renders a template with `html/template`, so
values are escaped: a name like `<a href=...>` arrives as text, not as a
link. Pass trusted markup as `template.HTML`.

- `name` is a slash-separated path inside the template root, such as
  `welcome.html` or `emails/welcome.html`. `../`, absolute paths and
  backslashes are rejected.
- The root is the `RootTemplate` directory on disk. With
  `WithTemplateFS(fsys)`, templates come from `fsys`, and a non-empty
  `RootTemplate` is a directory inside it.
- `WithTemplateLayouts("layouts/*.html")` parses the matching files before
  each page, and the page is what runs. A page can call partials with
  `{{template "footer.html"}}`, or use a layout and fill its blocks:

```html
<!-- layouts/base.html -->
<html><body><h1>{{block "title" .}}Hello{{end}}</h1>{{template "content" .}}</body></html>

<!-- welcome.html -->
{{template "base.html" .}}
{{define "title"}}Welcome{{end}}
{{define "content"}}<p>Hello {{upper .Name}}</p>{{end}}
```

```go
package example

import (
	"embed"
	"html/template"
	"strings"

	"github.com/the-lanky/go-utils/v3/gomail"
)

//go:embed templates
var templateFiles embed.FS

func open() (*gomail.Mailer, error) {
	return gomail.Open(gomail.GoMailConfig{
		Host: "smtp.example.com", Port: 587,
		RootTemplate: "templates", // a directory inside templateFiles
	},
		gomail.WithTemplateFS(templateFiles),
		gomail.WithTemplateLayouts("layouts/*.html"),
		gomail.WithTemplateFuncs(template.FuncMap{"upper": strings.ToUpper}),
		gomail.WithTemplateCache(),
	)
}
```

- Templates are read again on every call, so edits show up without a
  restart. In production, turn on `WithTemplateCache()` to parse each
  template once. With the cache on, file changes need a restart.
- A layout pattern that matches no file makes rendering fail.

> **Inline styles and links:** `html/template` replaces a value inside
> `style="..."` or `href="..."` with `ZgotmplZ` when it can't prove the value
> is safe, for example a `javascript:` URL or a colour taken from user input.
> Pass trusted values as `template.CSS` or `template.URL`.

`RenderTemplate(name, data)` is deprecated. It uses `text/template`, which
does **not** escape values, and reads `RootTemplate/name` from the disk only.

## Lifecycle

`Ping` dials the server and sends `NOOP`. `Close` has nothing to release,
since no connection stays open.

## Deprecated

`Init`, `NewEmail`, `SendMailOption.LoadTemplate` and `SendMail` still work.
Use `Open`, `Message`, `RenderHTMLTemplate` and `Mailer.Send` instead.
`Mailer.RenderTemplate` is deprecated too: use `RenderHTMLTemplate`.

`WithDialerOptions(func(*mail.Dialer))` and `Mailer.Dialer()` still work but
are deprecated: gomail no longer uses `gopkg.in/gomail.v2`, and these two
are the only places its `Dialer` type remains. Use `WithSMTPOptions`.
