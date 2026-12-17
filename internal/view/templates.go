package view

import (
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"strings"
	"sync"
)

// embedFunc is the function a layout calls where the view it wraps goes:
// {{embed}}.
const embedFunc = "embed"

// Templates are the views of the admin interface, parsed with html/template.
// A view is named by its path without ".html", such as "partials/spinner",
// and can call the others with {{template}}.
type Templates struct {
	// mu serializes rendering, because a layout's embed function is set on
	// the set of templates before it is executed.
	mu  sync.Mutex
	set *template.Template
}

// ParseTemplates parses the ".html" files of fsys with funcs.
func ParseTemplates(fsys fs.FS, funcs template.FuncMap) (*Templates, error) {
	set := template.New("").Funcs(funcs).Funcs(template.FuncMap{
		embedFunc: func() error { return fmt.Errorf("%s called outside a layout", embedFunc) },
	})
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		src, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		_, err = set.New(strings.TrimSuffix(path, ".html")).Parse(string(src))
		return err
	})
	if err != nil {
		return nil, err
	}
	return &Templates{set: set}, nil
}

// Render writes the view name with data to w. Each of layouts wraps the
// one before it, the first wraps the view, and calls {{embed}} where it goes.
func (t *Templates) Render(w io.Writer, name string, data any, layouts ...string) error {
	view := t.set.Lookup(name)
	if view == nil {
		return fmt.Errorf("render: template %s does not exist", name)
	}
	render := func() error { return view.Execute(w, data) }
	for _, layoutName := range layouts {
		layout := t.set.Lookup(layoutName)
		if layout == nil {
			return fmt.Errorf("render: layout %s does not exist", layoutName)
		}
		inner := render
		render = func() error {
			layout.Funcs(template.FuncMap{embedFunc: inner})
			return layout.Execute(w, data)
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	return render()
}
