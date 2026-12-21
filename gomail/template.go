package gomail

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"maps"
	"os"
	"path"
	"sync"
)

// templates holds the settings for RenderHTMLTemplate.
type templates struct {
	fsys    fs.FS // set by WithTemplateFS
	layouts []string
	funcs   template.FuncMap
	cache   bool

	resolveOnce sync.Once
	resolved    fs.FS
	resolveErr  error
	parsed      sync.Map // name -> *template.Template, when cache is on
}

// WithTemplateFS makes RenderHTMLTemplate read templates from fsys, for
// example an embed.FS, instead of the disk. A non-empty
// GoMailConfig.RootTemplate is then a directory inside fsys.
func WithTemplateFS(fsys fs.FS) Option {
	return func(m *Mailer) { m.tmpl.fsys = fsys }
}

// WithTemplateLayouts adds glob patterns (fs.Glob syntax, relative to the
// template root) for layout and partial files. RenderHTMLTemplate parses
// them with every page, then the page, and executes the page. A pattern
// that matches no file makes rendering fail.
func WithTemplateLayouts(patterns ...string) Option {
	return func(m *Mailer) { m.tmpl.layouts = append(m.tmpl.layouts, patterns...) }
}

// WithTemplateFuncs adds functions that every template parsed by
// RenderHTMLTemplate can call. Calling it again adds to the earlier ones.
func WithTemplateFuncs(funcs template.FuncMap) Option {
	return func(m *Mailer) {
		if m.tmpl.funcs == nil {
			m.tmpl.funcs = template.FuncMap{}
		}
		maps.Copy(m.tmpl.funcs, funcs)
	}
}

// WithTemplateCache makes RenderHTMLTemplate parse each template once and
// reuse it. It is off by default, so edits to template files show up
// without a restart.
func WithTemplateCache() Option {
	return func(m *Mailer) { m.tmpl.cache = true }
}

// RenderHTMLTemplate renders the template name with data using
// html/template, so values are escaped for HTML. Pass trusted markup as
// template.HTML (template.CSS and template.URL for style and link values).
//
// Templates are read from the RootTemplate directory, or from the
// WithTemplateFS file system. name is a slash-separated path relative to
// that root, such as "welcome.html" or "emails/welcome.html"; "..",
// absolute paths and backslashes are rejected.
func (m *Mailer) RenderHTMLTemplate(name string, data any) (string, error) {
	t, err := m.htmlTemplate(name)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("gomail: render %s: %w", name, err)
	}
	return buf.String(), nil
}

func (m *Mailer) htmlTemplate(name string) (*template.Template, error) {
	if !fs.ValidPath(name) || name == "." {
		return nil, fmt.Errorf("gomail: invalid template name %q: use a relative slash-separated path", name)
	}
	if m.tmpl.cache {
		if t, ok := m.tmpl.parsed.Load(name); ok {
			return t.(*template.Template), nil
		}
	}
	fsys, err := m.templateFS()
	if err != nil {
		return nil, err
	}
	t, err := parseHTMLTemplate(fsys, name, m.tmpl.layouts, m.tmpl.funcs)
	if err != nil {
		return nil, err
	}
	if m.tmpl.cache {
		actual, _ := m.tmpl.parsed.LoadOrStore(name, t)
		t = actual.(*template.Template)
	}
	return t, nil
}

// templateFS returns the file system templates are read from. It is
// resolved once, also for a mailer built without Open.
func (m *Mailer) templateFS() (fs.FS, error) {
	m.tmpl.resolveOnce.Do(func() {
		m.tmpl.resolved, m.tmpl.resolveErr = resolveTemplateFS(m.tmpl.fsys, m.conf.RootTemplate)
	})
	return m.tmpl.resolved, m.tmpl.resolveErr
}

func resolveTemplateFS(fsys fs.FS, root string) (fs.FS, error) {
	if fsys == nil {
		if root == "" {
			root = "."
		}
		return os.DirFS(root), nil
	}
	if root == "" || root == "." {
		return fsys, nil
	}
	sub, err := fs.Sub(fsys, path.Clean(root))
	if err != nil {
		return nil, fmt.Errorf("gomail: template root %q: %w", root, err)
	}
	return sub, nil
}

// parseHTMLTemplate parses the layouts, then the page, into a template
// named after the page's base name, so the page's {{define}} blocks override
// those in the layouts.
func parseHTMLTemplate(fsys fs.FS, name string, layouts []string, funcs template.FuncMap) (*template.Template, error) {
	t := template.New(path.Base(name))
	if len(funcs) > 0 {
		t = t.Funcs(funcs)
	}
	for _, pattern := range layouts {
		if _, err := t.ParseFS(fsys, pattern); err != nil {
			return nil, fmt.Errorf("gomail: template layouts %q: %w", pattern, err)
		}
	}
	src, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("gomail: template %s: %w", name, err)
	}
	if _, err := t.Parse(string(src)); err != nil {
		return nil, fmt.Errorf("gomail: template %s: %w", name, err)
	}
	return t, nil
}
