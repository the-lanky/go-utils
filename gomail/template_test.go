package gomail

import (
	"html/template"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"go.uber.org/zap"
)

func openTemplates(t *testing.T, root string, opts ...Option) *Mailer {
	t.Helper()
	opts = append([]Option{WithLogger(zap.NewNop())}, opts...)
	m, err := Open(GoMailConfig{Host: "smtp.example.com", Port: 587, RootTemplate: root}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func render(t *testing.T, m *Mailer, name string, data any) string {
	t.Helper()
	out, err := m.RenderHTMLTemplate(name, data)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRenderHTMLTemplateEscapes(t *testing.T) {
	fsys := fstest.MapFS{
		"page.html": {Data: []byte(`<p>{{.Name}}</p><a href="{{.Link}}">x</a>{{.Trusted}}`)},
	}
	m := openTemplates(t, "", WithTemplateFS(fsys))

	got := render(t, m, "page.html", map[string]any{
		"Name":    `<script>alert(1)</script>`,
		"Link":    "javascript:alert(1)",
		"Trusted": template.HTML("<b>ok</b>"),
	})
	want := `<p>&lt;script&gt;alert(1)&lt;/script&gt;</p><a href="#ZgotmplZ">x</a><b>ok</b>`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestRenderTemplateStillUnescaped(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "page.html"), `<p>{{.}}</p>`)
	m := openTemplates(t, dir)

	got, err := m.RenderTemplate("page.html", "<b>raw</b>")
	if err != nil {
		t.Fatal(err)
	}
	if got != "<p><b>raw</b></p>" {
		t.Fatalf("RenderTemplate must keep text/template output, got %s", got)
	}
}

func TestRenderHTMLTemplateFromDisk(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "emails", "welcome.html"), `Hi {{.}}`)
	m := openTemplates(t, dir)

	if got := render(t, m, "emails/welcome.html", "Ada"); got != "Hi Ada" {
		t.Fatalf("got %q", got)
	}
}

func TestRenderHTMLTemplateFSRoot(t *testing.T) {
	fsys := fstest.MapFS{
		"templates/welcome.html": {Data: []byte(`in root`)},
		"welcome.html":           {Data: []byte(`at top`)},
	}
	if got := render(t, openTemplates(t, "templates", WithTemplateFS(fsys)), "welcome.html", nil); got != "in root" {
		t.Fatalf("RootTemplate must be a directory inside the FS, got %q", got)
	}
	if got := render(t, openTemplates(t, "", WithTemplateFS(fsys)), "welcome.html", nil); got != "at top" {
		t.Fatalf("empty RootTemplate must use the FS root, got %q", got)
	}
}

func TestRenderHTMLTemplateInvalidRoot(t *testing.T) {
	m := openTemplates(t, "../outside", WithTemplateFS(fstest.MapFS{}))
	if _, err := m.RenderHTMLTemplate("welcome.html", nil); err == nil {
		t.Fatal("want an error for a RootTemplate outside the FS")
	}
}

func TestRenderHTMLTemplateRejectsBadNames(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "ok.html"), "ok")
	m := openTemplates(t, filepath.Join(dir, "sub"))

	for _, name := range []string{"", ".", "../ok.html", "/etc/passwd", "a/../ok.html", "./ok.html"} {
		if _, err := m.RenderHTMLTemplate(name, nil); err == nil || !strings.Contains(err.Error(), "invalid template name") {
			t.Errorf("%q: err = %v, want invalid template name", name, err)
		}
	}
}

func TestRenderHTMLTemplateLayoutsAndFuncs(t *testing.T) {
	fsys := fstest.MapFS{
		"layouts/base.html":   {Data: []byte(`<main>{{block "content" .}}default{{end}}</main>{{template "footer.html"}}`)},
		"layouts/footer.html": {Data: []byte(`<footer>bye</footer>`)},
		"emails/welcome.html": {Data: []byte(`{{template "base.html" .}}{{define "content"}}Hi {{shout .}}{{end}}`)},
		"emails/plain.html":   {Data: []byte(`{{template "base.html" .}}`)},
		"emails/partial.html": {Data: []byte(`<p>{{.}}</p>{{template "footer.html"}}`)},
	}
	m := openTemplates(t, "",
		WithTemplateFS(fsys),
		WithTemplateLayouts("layouts/*.html"),
		WithTemplateFuncs(template.FuncMap{"shout": strings.ToUpper}),
	)

	tests := map[string]string{
		"emails/welcome.html": "<main>Hi ADA</main><footer>bye</footer>",
		"emails/plain.html":   "<main>default</main><footer>bye</footer>",
		"emails/partial.html": "<p>ada</p><footer>bye</footer>",
	}
	for name, want := range tests {
		data := "ada"
		if name == "emails/welcome.html" {
			data = "Ada"
		}
		if got := render(t, m, name, data); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}

func TestRenderHTMLTemplateLayoutPatternWithoutMatch(t *testing.T) {
	fsys := fstest.MapFS{"page.html": {Data: []byte(`x`)}}
	m := openTemplates(t, "", WithTemplateFS(fsys), WithTemplateLayouts("layouts/*.html"))
	if _, err := m.RenderHTMLTemplate("page.html", nil); err == nil {
		t.Fatal("want an error when a layout pattern matches no file")
	}
}

func TestRenderHTMLTemplateCache(t *testing.T) {
	for _, cache := range []bool{false, true} {
		dir := t.TempDir()
		page := filepath.Join(dir, "page.html")
		writeFile(t, page, "v1")
		var opts []Option
		if cache {
			opts = append(opts, WithTemplateCache())
		}
		m := openTemplates(t, dir, opts...)

		render(t, m, "page.html", nil)
		writeFile(t, page, "v2")
		got := render(t, m, "page.html", nil)

		want := "v2"
		if cache {
			want = "v1"
		}
		if got != want {
			t.Errorf("cache=%v: got %q, want %q", cache, got, want)
		}
	}
}

func TestWithTemplateFuncsCopiesMap(t *testing.T) {
	funcs := template.FuncMap{"greet": func() string { return "hi" }}
	m := openTemplates(t, "", WithTemplateFS(fstest.MapFS{"p.html": {Data: []byte(`{{greet}}`)}}), WithTemplateFuncs(funcs))
	funcs["greet"] = func() string { return "changed" }

	if got := render(t, m, "p.html", nil); got != "hi" {
		t.Fatalf("got %q: changing the caller's map must not change the mailer", got)
	}
}

func TestRenderHTMLTemplateConcurrent(t *testing.T) {
	fsys := fstest.MapFS{"p.html": {Data: []byte(`<p>{{.}}</p>`)}}
	for _, cache := range []bool{false, true} {
		opts := []Option{WithTemplateFS(fsys)}
		if cache {
			opts = append(opts, WithTemplateCache())
		}
		m := openTemplates(t, "", opts...)

		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if got, err := m.RenderHTMLTemplate("p.html", "<x>"); err != nil || got != "<p>&lt;x&gt;</p>" {
					t.Errorf("got %q, %v", got, err)
				}
			}()
		}
		wg.Wait()
	}
}
