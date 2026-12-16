package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/theme"
	"gorm.io/gorm"
)

// adminRequest is a request of TestAdminPages.
type adminRequest struct {
	name     string // the file of the expected response, responses/<name>.golden
	method   string
	path     string
	form     url.Values // the urlencoded body, if any
	htmx     bool       // send HX-Request: true
	signedIn bool       // send the session cookie of the admin
	cookie   string     // the Cookie header to send instead, if not empty
}

// newAdminApp builds the app with the content of seedContent and returns it
// with the values of the :id parameters. The dates of the default storage
// are fixed, because the admin interface shows them. They are in the local
// time zone, in which the admin interface shows them, so the page is the same
// in every time zone. language, if not empty,
// is the language of the admin interface; the app is built again after it is
// stored, because the language is read at startup.
func newAdminApp(t *testing.T, language string) (*umonoApp, map[string]string) {
	t.Helper()

	app, db := newTestApp(t)
	ids := seedContent(t, db)

	fixed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local)
	if err := db.Model(&models.Storage{}).Where("id = ?", ids["/admin/settings/storage/"]).
		UpdateColumns(map[string]any{"created_at": fixed, "updated_at": fixed}).Error; err != nil {
		t.Fatalf("fix the dates of the storage: %v", err)
	}

	if language == "" {
		return app, ids
	}
	if err := db.Create(&models.Option{Key: "language", Value: language}).Error; err != nil {
		t.Fatalf("create the language option: %v", err)
	}
	return rebuildApp(t, db), ids
}

// rebuildApp builds the app of db again.
func rebuildApp(t *testing.T, db *gorm.DB) *umonoApp {
	t.Helper()

	app, err := newApp(db, newTestSecret(t), "", theme.RegistryURL)
	if err != nil {
		t.Fatalf("new app: %v", err)
	}
	return app
}

// adminResponses returns the absolute path of testdata/admin/responses. It
// is called before the test changes its working directory.
func adminResponses(t *testing.T) string {
	t.Helper()

	responses, err := filepath.Abs(filepath.Join("testdata", "admin", "responses"))
	if err != nil {
		t.Fatalf("abs %s: %v", filepath.Join("testdata", "admin", "responses"), err)
	}
	return responses
}

// checkAdminResponses sends requests to app and compares each response, as
// visitorResponse writes it, with its file in responses, the directory
// adminResponses returns. With -update the files are written instead.
func checkAdminResponses(t *testing.T, app http.Handler, responses string, ids map[string]string, requests []adminRequest) {
	t.Helper()

	if *updateVisitor {
		if err := os.MkdirAll(responses, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", responses, err)
		}
	}

	cookie := loginCookie(t, app)

	for _, r := range requests {
		t.Run(r.name, func(t *testing.T) {
			path := r.path
			for prefix, id := range ids {
				path = strings.ReplaceAll(path, prefix+":id", prefix+id)
			}

			var req *http.Request
			if r.form != nil {
				req = httptest.NewRequest(r.method, path, strings.NewReader(r.form.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			} else {
				req = httptest.NewRequest(r.method, path, nil)
			}
			if r.htmx {
				req.Header.Set("HX-Request", "true")
			}
			if r.signedIn {
				req.Header.Set("Cookie", cookie)
			}
			if r.cookie != "" {
				req.Header.Set("Cookie", r.cookie)
			}

			got := visitorResponse(t, serve(t, app, req))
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
				t.Errorf("%s %s differs from %s\ngot:\n%s\nwant:\n%s", r.method, path, file, got, want)
			}
		})
	}
}

// TestAdminPages pins the pages and the htmx partials of the admin interface:
// each response must equal its file in testdata/admin/responses. The files
// were recorded with Fiber and its template engine. Moving the admin
// interface to net/http and html/template does not change them. Update them
// with: go test ./cmd/umono -run TestAdminPages -update
func TestAdminPages(t *testing.T) {
	responses := adminResponses(t)
	app, ids := newAdminApp(t, "")

	get := func(name, path string) adminRequest {
		return adminRequest{name: name, method: http.MethodGet, path: path, signedIn: true}
	}
	htmx := func(name, path string) adminRequest {
		return adminRequest{name: name, method: http.MethodGet, path: path, htmx: true, signedIn: true}
	}

	checkAdminResponses(t, app, responses, ids, []adminRequest{
		get("index", "/admin"),
		htmx("index-htmx", "/admin"),
		get("site-page-new", "/admin/site-pages/new"),
		get("site-page", "/admin/site-pages/:id"),
		htmx("site-page-editor", "/admin/site-pages/:id/editor"),
		htmx("site-page-list", "/admin/site-pages/list"),
		htmx("site-page-layout-info", "/admin/site-pages/layout-info"),
		get("component-new", "/admin/components/new"),
		get("component", "/admin/components/:id"),
		htmx("component-editor", "/admin/components/:id/editor"),
		htmx("component-list", "/admin/components/list"),
		get("settings", "/admin/settings"),
		get("settings-general", "/admin/settings/general"),
		get("settings-404-page", "/admin/settings/404-page"),
		get("settings-themes", "/admin/settings/themes"),
		get("settings-theme-pages", "/admin/settings/themes/pages"),
		get("settings-robots-txt", "/admin/settings/robots-txt"),
		get("settings-storage", "/admin/settings/storage"),
		get("settings-storage-new", "/admin/settings/storage/new"),
		get("settings-storage-show", "/admin/settings/storage/:id"),
		get("settings-about", "/admin/settings/about"),
		get("system", "/admin/system"),
		get("system-jobs", "/admin/system/jobs"),
		get("system-errors", "/admin/system/errors"),
		get("context", "/admin/context"),
		get("context-new", "/admin/context/new"),
		get("context-edit", "/admin/context/:id"),
		get("media", "/admin/media"),
		get("media-new", "/admin/media/new"),
		get("media-show", "/admin/media/:id"),
		htmx("media-list", "/admin/media/list"),
		htmx("media-library", "/admin/media/library"),
		{name: "login", method: http.MethodGet, path: "/admin/login"},
		{name: "login-invalid", method: http.MethodPost, path: "/login", htmx: true,
			form: url.Values{"username": {testAdminUsername}, "password": {"wrong"}}},
	})
}

// TestAdminPagesInAnotherLanguage pins a page of the admin interface in
// Turkish, so the translations of the templates are pinned too.
func TestAdminPagesInAnotherLanguage(t *testing.T) {
	responses := adminResponses(t)
	app, ids := newAdminApp(t, "tr")

	checkAdminResponses(t, app, responses, ids, []adminRequest{
		{name: "settings-general-tr", method: http.MethodGet, path: "/admin/settings/general", signedIn: true},
		{name: "login-tr", method: http.MethodGet, path: "/admin/login"},
	})
}

// TestAdminGuards pins how the middlewares of the admin interface answer:
// a request without a session is sent to the login page, the login page
// sends a signed-in admin to the admin interface, and the htmx-only routes
// answer other requests with 404. The redirects carry the language of the
// admin interface in Content-Language.
func TestAdminGuards(t *testing.T) {
	responses := adminResponses(t)
	app, ids := newAdminApp(t, "")

	unknown := "session_id=" + strings.Repeat("0", 64)

	checkAdminResponses(t, app, responses, ids, []adminRequest{
		{name: "guard-page", method: http.MethodGet, path: "/admin/settings/general"},
		{name: "guard-page-htmx", method: http.MethodGet, path: "/admin/settings/general", htmx: true},
		{name: "guard-index", method: http.MethodGet, path: "/admin"},
		{name: "guard-htmx-only", method: http.MethodGet, path: "/admin/site-pages/list"},
		{name: "guard-post-htmx", method: http.MethodPost, path: "/admin/site-pages", htmx: true,
			form: url.Values{"name": {"New"}, "slug": {"new"}}},
		{name: "guard-unknown-session", method: http.MethodGet, path: "/admin/settings/general", cookie: unknown},
		{name: "guard-unknown-session-htmx", method: http.MethodGet, path: "/admin/settings/general", htmx: true, cookie: unknown},
		{name: "guest-login", method: http.MethodGet, path: "/admin/login", signedIn: true},
		{name: "guest-login-htmx", method: http.MethodGet, path: "/admin/login", htmx: true, signedIn: true},
		{name: "login-htmx", method: http.MethodGet, path: "/admin/login", htmx: true},
		{name: "htmx-only-get", method: http.MethodGet, path: "/admin/site-pages/list", signedIn: true},
		{name: "htmx-only-post", method: http.MethodPost, path: "/admin/options/robots-txt", signedIn: true,
			form: url.Values{"robots_txt": {"User-agent: *"}}},
		{name: "htmx-only-delete", method: http.MethodDelete, path: "/admin/components/:id", signedIn: true},
		{name: "htmx-only-logout", method: http.MethodPost, path: "/admin/logout", signedIn: true},
	})

	trApp, trIDs := newAdminApp(t, "tr")
	checkAdminResponses(t, trApp, responses, trIDs, []adminRequest{
		{name: "guard-page-tr", method: http.MethodGet, path: "/admin/settings/general"},
		{name: "guard-page-htmx-tr", method: http.MethodGet, path: "/admin/settings/general", htmx: true},
	})
}
