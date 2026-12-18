package service

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/umono-cms/themecore"
	"github.com/umono-cms/umono/internal/models"
)

// installTestTheme writes a theme package under themesDir, at the install
// path path, with the contract id and version. It is a copy of the fixture
// package of the other tests, with the identity of the copy changed.
func installTestTheme(t *testing.T, themesDir, path, contractID, contractVersion string) {
	t.Helper()

	org, rest, _ := strings.Cut(path, "/")
	id, version, ok := strings.Cut(rest, "/")
	if !ok {
		t.Fatalf("path %q is not org/id/version", path)
	}

	files := map[string][]byte{}
	for _, name := range []string{"built.toml", "contract.toml", "attributes.toml", "LICENSE"} {
		b, err := os.ReadFile(filepath.Join("..", "theme", "testdata", "package", name))
		if err != nil {
			t.Fatalf("read fixture %s: %v", name, err)
		}
		files[name] = b
	}
	files["assets/theme.css"] = themecore.FallbackCSS()

	files["built.toml"] = bytes.Replace(files["built.toml"], []byte(`id = "acme/minimal"`), []byte(`id = "`+org+"/"+id+`"`), 1)
	files["built.toml"] = bytes.Replace(files["built.toml"], []byte(`version = "0.1.0"`), []byte(`version = "`+version+`"`), 1)
	files["built.toml"] = bytes.Replace(files["built.toml"], []byte(`contract = "example/blog@v1.0"`), []byte(`contract = "`+contractID+"@"+contractVersion+`"`), 1)
	files["contract.toml"] = bytes.Replace(files["contract.toml"], []byte(`id = "example/blog"`), []byte(`id = "`+contractID+`"`), 1)
	files["contract.toml"] = bytes.Replace(files["contract.toml"], []byte(`version = "v1.0"`), []byte(`version = "`+contractVersion+`"`), 1)

	sum, err := themecore.Checksums(themecore.Package{Files: files})
	if err != nil {
		t.Fatalf("checksums: %v", err)
	}
	files["checksums.json"] = sum

	for name, b := range files {
		full := filepath.Join(themesDir, filepath.FromSlash(path), filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
		}
		if err := os.WriteFile(full, b, 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
}

func TestCheckActiveReportsTheFailingThemeOnly(t *testing.T) {
	ctx := context.Background()
	blog := models.Contract{Org: "example", Name: "blog", Major: 1, Minor: 0}.Group()
	page := models.Contract{Org: "umono", Name: "page", Major: 0, Minor: 1}.Group()

	svc, db, themesDir, _ := newPendingTestService(t, &fakeRegistry{}, nil)
	if _, err := svc.Activate(ctx, "acme/minimal/0.1.0"); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	installTestTheme(t, themesDir, "umono/page/0.1.0", "umono/page", "v0.1")
	if _, err := svc.Activate(ctx, "umono/page/0.1.0"); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	// The files of the blog theme change after its activation, so its checks
	// of loading fail.
	breakLicense(t, themesDir)

	checked, _ := restart(t, db, themesDir)

	failures, err := checked.CheckActive(ctx)
	if err != nil {
		t.Fatalf("CheckActive: %v", err)
	}
	if len(failures) != 1 {
		t.Fatalf("len(failures) = %d, want 1", len(failures))
	}
	if failures[0].Path != "acme/minimal/0.1.0" {
		t.Fatalf("failures[0].Path = %q, want %q", failures[0].Path, "acme/minimal/0.1.0")
	}
	if failures[0].Err == nil {
		t.Fatalf("failures[0].Err = nil, want non-nil")
	}

	for _, g := range []models.ContractGroup{blog, page} {
		if _, ok := checked.Loaded(g); ok {
			t.Fatalf("checked.Loaded(%v) = true, want false", g)
		}
		if _, ok := checked.Broken(g); ok {
			t.Fatalf("checked.Broken(%v) = true, want false", g)
		}
	}
}

func TestCheckActiveWithoutActiveTheme(t *testing.T) {
	ctx := context.Background()

	svc, _, _, _ := newPendingTestService(t, &fakeRegistry{}, nil)

	failures, err := svc.CheckActive(ctx)
	if err != nil {
		t.Fatalf("CheckActive: %v", err)
	}
	if failures == nil {
		t.Fatalf("failures = nil, want empty")
	}
	if len(failures) != 0 {
		t.Fatalf("len(failures) = %d, want 0", len(failures))
	}
}
