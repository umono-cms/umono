package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/umono-cms/themecore"
	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/theme"
	"gorm.io/gorm"
)

// installVisitorTheme installs the theme package in dir, the absolute path of
// testdata/visitor/theme, at themes/acme/minimal/0.1.0 of the working
// directory with its checksums.json. It stores the record of its contract and
// makes it the active theme of the contract's group. It returns the ID of the
// record.
func installVisitorTheme(t *testing.T, db *gorm.DB, dir string) uint {
	t.Helper()

	files := map[string][]byte{}
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = content
		return nil
	}); err != nil {
		t.Fatalf("read the theme package in %s: %v", dir, err)
	}

	sum, err := themecore.Checksums(themecore.Package{Files: files})
	if err != nil {
		t.Fatalf("checksums of the theme package: %v", err)
	}
	files["checksums.json"] = sum

	base := filepath.Join("themes", "acme", "minimal", "0.1.0")
	for name, content := range files {
		full := filepath.Join(base, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
		}
		if err := os.WriteFile(full, content, 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}

	src := files["contract.toml"]
	checksum := sha256.Sum256(src)
	rec := models.Contract{
		Org:      "example",
		Name:     "blog",
		Major:    1,
		Minor:    0,
		Source:   string(src),
		Checksum: hex.EncodeToString(checksum[:]),
	}
	if err := db.Create(&rec).Error; err != nil {
		t.Fatalf("create the contract record: %v", err)
	}

	value, err := json.Marshal([]models.ThemeOption{{
		Path:       "acme/minimal/0.1.0",
		ContractID: "example/blog@v1.0",
	}})
	if err != nil {
		t.Fatalf("marshal the active themes: %v", err)
	}
	if err := db.Create(&models.Option{Key: "active_themes", Value: string(value)}).Error; err != nil {
		t.Fatalf("create the active_themes option: %v", err)
	}

	return rec.ID
}

// newVisitorApp builds the app of the site in testdata/visitor: an active
// theme, a page bound to its post layout, an uploaded image, a favicon, a
// robots.txt and the site address. The app is built again after the site is
// stored, because it loads the favicon and the active themes at startup.
func newVisitorApp(t *testing.T) *fiber.App {
	t.Helper()

	dir, err := filepath.Abs(filepath.Join("testdata", "visitor"))
	if err != nil {
		t.Fatalf("abs %s: %v", filepath.Join("testdata", "visitor"), err)
	}

	_, db := newTestApp(t)

	contractID := installVisitorTheme(t, db, filepath.Join(dir, "theme"))

	robots, err := os.ReadFile(filepath.Join(dir, "robots.txt"))
	if err != nil {
		t.Fatalf("read robots.txt: %v", err)
	}

	favicon, err := os.ReadFile(filepath.Join(dir, "favicon.png"))
	if err != nil {
		t.Fatalf("read favicon.png: %v", err)
	}

	upload, err := os.ReadFile(filepath.Join(dir, "upload.png"))
	if err != nil {
		t.Fatalf("read upload.png: %v", err)
	}

	post, err := os.ReadFile(filepath.Join(dir, "post.comp"))
	if err != nil {
		t.Fatalf("read post.comp: %v", err)
	}

	if err := db.Create(&models.Option{Key: service.SiteURLOptionKey, Value: "https://example.com"}).Error; err != nil {
		t.Fatalf("create the site_url option: %v", err)
	}

	if err := db.Create(&models.Option{Key: service.RobotsTxtOptionKey, Value: string(robots)}).Error; err != nil {
		t.Fatalf("create the robots_txt option: %v", err)
	}

	faviconSum := sha256.Sum256(favicon)
	if err := db.Create(&models.Favicon{
		ID:          models.FaviconID,
		Content:     favicon,
		ContentType: "image/png",
		SHA256:      hex.EncodeToString(faviconSum[:]),
	}).Error; err != nil {
		t.Fatalf("create the favicon: %v", err)
	}

	if err := os.MkdirAll("uploads", 0o755); err != nil {
		t.Fatalf("mkdir uploads: %v", err)
	}

	if err := os.WriteFile(filepath.Join("uploads", "visitor.png"), upload, 0o644); err != nil {
		t.Fatalf("write uploads/visitor.png: %v", err)
	}

	uploadSum := sha256.Sum256(upload)
	if err := db.Create(&models.Media{
		ID:           "visitor",
		StorageID:    service.DefaultLocalStorageID,
		OriginalName: "visitor.png",
		PathKey:      "visitor.png",
		MimeType:     "image/png",
		Size:         int64(len(upload)),
		Hash:         hex.EncodeToString(uploadSum[:]),
		Metadata:     models.JSONMap{"width": 640, "height": 480},
	}).Error; err != nil {
		t.Fatalf("create the media record: %v", err)
	}

	layoutID := "post"
	lastModified := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := db.Create(&models.SitePage{
		Name:           "Post",
		Slug:           "post",
		Content:        string(post),
		Enabled:        true,
		ContractID:     &contractID,
		LayoutID:       &layoutID,
		LastModifiedAt: &lastModified,
	}).Error; err != nil {
		t.Fatalf("create the page record: %v", err)
	}

	app, err := newApp(db, newTestSecret(t), "", theme.RegistryURL)
	if err != nil {
		t.Fatalf("new app: %v", err)
	}

	return app
}

// serverHeaders are the headers the HTTP server writes on its own. They are
// not Umono's and are left out of the expected responses.
var serverHeaders = map[string]bool{"Date": true, "Content-Length": true}

// nonceInCSP finds the nonce in a Content-Security-Policy.
var nonceInCSP = regexp.MustCompile("'nonce-([^']+)'")

// visitorResponse returns res as an expected response of
// testdata/visitor/responses: the status, the headers sorted by name, an
// empty line and the body. serverHeaders are left out. A 304 leaves out
// Content-Type too: a 304 does not describe a body (RFC 9110, 15.4.5) and
// net/http removes it. The nonce of the Content-Security-Policy changes with
// each request and is written as NONCE wherever it occurs.
func visitorResponse(t *testing.T, res *http.Response) []byte {
	t.Helper()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read the response body: %v", err)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatalf("close the response body: %v", err)
	}

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "%d %s\n", res.StatusCode, http.StatusText(res.StatusCode))

	keys := make([]string, 0, len(res.Header))
	for key := range res.Header {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		if serverHeaders[key] {
			continue
		}
		if key == "Content-Type" && res.StatusCode == http.StatusNotModified {
			continue
		}
		for _, value := range res.Header[key] {
			fmt.Fprintf(&buf, "%s: %s\n", key, value)
		}
	}

	buf.WriteString("\n")
	buf.Write(body)

	if m := nonceInCSP.FindStringSubmatch(res.Header.Get("Content-Security-Policy")); m != nil {
		return bytes.ReplaceAll(buf.Bytes(), []byte(m[1]), []byte("NONCE"))
	}
	return buf.Bytes()
}

// updateVisitor rewrites testdata/visitor/responses from the responses of
// TestVisitorSurface: go test ./cmd/umono -run TestVisitorSurface -update
var updateVisitor = flag.Bool("update", false, "rewrite testdata/visitor/responses")

// serveVisitor sends req to app and returns the response. It and the type of
// app are the only parts of TestVisitorSurface that depend on the HTTP
// framework.
func serveVisitor(t *testing.T, app *fiber.App, req *http.Request) *http.Response {
	t.Helper()

	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL, err)
	}

	return res
}

// TestVisitorSurface pins the responses of the paths a visitor and a theme
// see: the pages, /_theme/, /_umono/, /robots.txt, /sitemap.xml,
// /favicon.ico, /static/ and /uploads/. Each response, as visitorResponse
// writes it, must equal its file in testdata/visitor/responses. The files were
// recorded with Fiber. Moving the HTTP layer to net/http does not change them;
// it changes only serveVisitor and the type of the app. The requests are for
// the host example.com, as httptest.NewRequest makes them, so the page's
// image on http://example.com is of the page's own origin.
func TestVisitorSurface(t *testing.T) {
	responses, err := filepath.Abs(filepath.Join("testdata", "visitor", "responses"))
	if err != nil {
		t.Fatalf("abs %s: %v", filepath.Join("testdata", "visitor", "responses"), err)
	}

	app := newVisitorApp(t)

	installed, err := theme.CheckInstalled("themes", "acme/minimal/0.1.0")
	if err != nil {
		t.Fatalf("check the installed theme: %v", err)
	}
	release := installed.Release
	fallback := theme.NewFallback().Release

	requests := []struct {
		name       string // the file of the expected response, responses/<name>.golden
		method     string
		path       string
		revalidate bool // send the ETag of a GET of path in If-None-Match
	}{
		{"page", http.MethodGet, "/post", false},
		{"page-trailing-slash", http.MethodGet, "/post/", false},
		{"page-double-slash", http.MethodGet, "/post//", false},
		{"page-head", http.MethodHead, "/post", false},
		{"page-not-modified", http.MethodGet, "/post", true},
		{"not-found", http.MethodGet, "/missing", false},
		{"theme-css", http.MethodGet, "/_theme/" + release + "/theme.css", false},
		{"theme-font", http.MethodGet, "/_theme/" + release + "/fonts/body.woff2", false},
		{"fallback-theme-css", http.MethodGet, "/_theme/" + fallback + "/theme.css", false},
		{"umono-shell-css", http.MethodGet, "/_umono/umono-shell.css", false},
		{"umono-shell-css-not-modified", http.MethodGet, "/_umono/umono-shell.css", true},
		{"umono-root-js", http.MethodGet, "/_umono/umono-root.js", false},
		{"umono-root-js-not-modified", http.MethodGet, "/_umono/umono-root.js", true},
		{"robots-txt", http.MethodGet, "/robots.txt", false},
		{"sitemap-xml", http.MethodGet, "/sitemap.xml", false},
		{"favicon", http.MethodGet, "/favicon.ico", false},
		{"favicon-not-modified", http.MethodGet, "/favicon.ico", true},
		{"static", http.MethodGet, "/static/css/editor-font.css", false},
		{"upload", http.MethodGet, "/uploads/visitor.png", false},
	}

	if *updateVisitor {
		if err := os.MkdirAll(responses, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", responses, err)
		}
	}

	for _, r := range requests {
		t.Run(r.name, func(t *testing.T) {
			req := httptest.NewRequest(r.method, r.path, nil)

			if r.revalidate {
				first := serveVisitor(t, app, httptest.NewRequest(http.MethodGet, r.path, nil))
				first.Body.Close()
				etag := first.Header.Get("ETag")
				if etag == "" {
					t.Fatalf("GET %s: no ETag", r.path)
				}
				req.Header.Set("If-None-Match", etag)
			}

			got := visitorResponse(t, serveVisitor(t, app, req))
			file := filepath.Join(responses, r.name+".golden")

			if *updateVisitor {
				if err := os.WriteFile(file, got, 0o644); err != nil {
					t.Fatalf("write %s: %v", file, err)
				}
				return
			}

			want, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("read %s: %v", file, err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s %s differs from %s\ngot:\n%s\nwant:\n%s", r.method, r.path, file, got, want)
			}
		})
	}
}
