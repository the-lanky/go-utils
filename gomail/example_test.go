package gomail_test

import (
	"context"
	"embed"
	"fmt"
	"html/template"
	"strings"
	"time"

	"github.com/the-lanky/go-utils/v3/goapp"
	"github.com/the-lanky/go-utils/v3/gomail"
)

func Example() {
	ctx := context.Background()
	var app *goapp.App // goapp.New(...)

	mailer, err := gomail.Open(gomail.GoMailConfig{
		Host: "smtp.example.com", Port: 587,
		Username: "apikey", Password: "secret",
		From:         "Orders <no-reply@example.com>", // used when Message.From is empty
		RootTemplate: "templates",                     // RenderHTMLTemplate reads templates/<name>
	}, gomail.WithLogger(app.Logger()), gomail.WithTimeout(15*time.Second))
	if err != nil {
		panic(err)
	}
	app.Register("smtp", mailer)

	body, err := mailer.RenderHTMLTemplate("welcome.html", map[string]string{"Name": "Ana"})
	if err != nil {
		panic(err)
	}
	_ = mailer.Send(ctx, gomail.Message{
		Subject:     "Welcome",
		To:          []string{"ana@example.com"},
		Body:        body, // HTML
		Attachments: []string{"terms.pdf"},
	})
}

//go:embed testdata/templates
var templateFiles embed.FS

func ExampleWithTemplateFS() {
	mailer, err := gomail.Open(gomail.GoMailConfig{
		Host: "smtp.example.com", Port: 587,
		RootTemplate: "testdata/templates", // a directory inside the embedded files
	},
		gomail.WithTemplateFS(templateFiles),
		gomail.WithTemplateLayouts("layouts/*.html"),
		gomail.WithTemplateFuncs(template.FuncMap{"upper": strings.ToUpper}),
		gomail.WithTemplateCache(),
	)
	if err != nil {
		panic(err)
	}

	body, err := mailer.RenderHTMLTemplate("welcome.html", map[string]string{"Name": "<Ana>"})
	if err != nil {
		panic(err)
	}
	fmt.Println(body)
	// Output:
	// <html><body><h1>Welcome</h1><p>Hello &lt;ANA&gt;</p></body></html>
}
