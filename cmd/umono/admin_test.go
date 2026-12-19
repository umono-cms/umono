package main

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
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
	form     url.Values        // the urlencoded body, if any
	htmx     bool              // send HX-Request: true
	signedIn bool              // send the session cookie of the admin
	cookie   string            // the Cookie header to send instead, if not empty
	header   map[string]string // more request headers
	file     *adminFile        // a file to send with form as multipart/form-data
}

// adminFile is a file of a multipart/form-data request of an adminRequest.
type adminFile struct {
	field   string // the name of the form field
	name    string // the file name
	content []byte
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

// uuids finds UUIDs, such as the IDs of uploaded media and of storages,
// which are random. checkAdminResponses writes them as UUID.
var uuids = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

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
			switch {
			case r.file != nil:
				var body bytes.Buffer
				mw := multipart.NewWriter(&body)
				for key, values := range r.form {
					for _, value := range values {
						if err := mw.WriteField(key, value); err != nil {
							t.Fatalf("write the field %s: %v", key, err)
						}
					}
				}
				part, err := mw.CreateFormFile(r.file.field, r.file.name)
				if err != nil {
					t.Fatalf("create the file part: %v", err)
				}
				if _, err := part.Write(r.file.content); err != nil {
					t.Fatalf("write the file part: %v", err)
				}
				if err := mw.Close(); err != nil {
					t.Fatalf("close the multipart body: %v", err)
				}
				req = httptest.NewRequest(r.method, path, &body)
				req.Header.Set("Content-Type", mw.FormDataContentType())
			case r.form != nil:
				req = httptest.NewRequest(r.method, path, strings.NewReader(r.form.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			default:
				req = httptest.NewRequest(r.method, path, nil)
			}
			for key, value := range r.header {
				req.Header.Set(key, value)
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

			got := uuids.ReplaceAll(visitorResponse(t, serve(t, app, req)), []byte("UUID"))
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
		get("settings-updates", "/admin/settings/updates"),
		// The settings menu swaps only the content and the menu.
		{name: "settings-updates-htmx", method: http.MethodGet, path: "/admin/settings/updates", htmx: true, signedIn: true,
			header: map[string]string{"HX-Target": "settings-content"}},
		get("settings-admin-api", "/admin/settings/admin-api"),
		// The settings menu swaps only the content and the menu.
		{name: "settings-admin-api-htmx", method: http.MethodGet, path: "/admin/settings/admin-api", htmx: true, signedIn: true,
			header: map[string]string{"HX-Target": "settings-content"}},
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
		{name: "settings-updates-tr", method: http.MethodGet, path: "/admin/settings/updates", signedIn: true},
		{name: "settings-admin-api-tr", method: http.MethodGet, path: "/admin/settings/admin-api", signedIn: true},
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

// TestAdminActions pins the answers of the handlers of the admin interface
// to the requests that change the site, in the order of the list: creating,
// updating, previewing and deleting pages, globals and site contexts,
// storages, options, uploading media and the requests these handlers refuse.
// The files were recorded with Fiber. Moving the handlers to net/http does
// not change them.
func TestAdminActions(t *testing.T) {
	responses := adminResponses(t)
	upload, err := os.ReadFile(filepath.Join("testdata", "visitor", "upload.png"))
	if err != nil {
		t.Fatalf("read upload.png: %v", err)
	}
	app, ids := newAdminApp(t, "")

	htmx := func(name, method, path string, form url.Values) adminRequest {
		return adminRequest{name: name, method: method, path: path, form: form, htmx: true, signedIn: true}
	}
	mediaJSON := map[string]string{"X-Umono-Media-Upload": "true"}

	checkAdminResponses(t, app, responses, ids, []adminRequest{
		htmx("action-page-create", http.MethodPost, "/admin/site-pages",
			url.Values{"name": {"About"}, "slug": {"about"}, "content": {"# About\n{{ GREETING }}"}, "enabled": {"on"}}),
		htmx("action-page-create-invalid", http.MethodPost, "/admin/site-pages",
			url.Values{"name": {"Bad"}, "slug": {"Bad Slug"}, "content": {"x"}}),
		htmx("action-page-update", http.MethodPut, "/admin/site-pages/3",
			url.Values{"id": {"3"}, "name": {"About us"}, "slug": {"about-us"}, "title": {"About"}, "content": {"# About us"}, "enabled": {"on"}}),
		htmx("action-page-preview", http.MethodPost, "/admin/site-pages/preview",
			url.Values{"id": {"3"}, "content": {"# Preview\n{{ GREETING }}"}}),
		htmx("action-page-layout-info", http.MethodGet, "/admin/site-pages/layout-info?current=&layout=", nil),
		htmx("action-page-list", http.MethodGet, "/admin/site-pages/list?offset=0&active=3", nil),
		htmx("action-page-delete", http.MethodDelete, "/admin/site-pages/3", nil),
		htmx("action-page-delete-bad-id", http.MethodDelete, "/admin/site-pages/abc", nil),
		htmx("action-not-found-preview", http.MethodPost, "/admin/not-found-page/preview",
			url.Values{"content": {"# Missing"}}),
		htmx("action-not-found-save", http.MethodPost, "/admin/options/not-found-page-option",
			url.Values{"title": {"Missing"}, "content": {"# Missing"}}),
		htmx("action-component-create", http.MethodPost, "/admin/components",
			url.Values{"name": {"FOOTER"}, "content": {"Footer"}}),
		htmx("action-component-create-invalid", http.MethodPost, "/admin/components",
			url.Values{"name": {"bad name"}, "content": {"x"}}),
		htmx("action-component-update", http.MethodPut, "/admin/components/2",
			url.Values{"id": {"2"}, "name": {"FOOTER"}, "content": {"Footer 2"}}),
		htmx("action-component-preview", http.MethodPost, "/admin/components/preview",
			url.Values{"name": {"FOOTER"}, "content": {"**Footer**"}}),
		htmx("action-component-list", http.MethodGet, "/admin/components/list?offset=0&active=2", nil),
		htmx("action-component-delete", http.MethodDelete, "/admin/components/2", nil),
		htmx("action-component-delete-bad-id", http.MethodDelete, "/admin/components/abc", nil),
		htmx("action-context-create", http.MethodPost, "/admin/context",
			url.Values{"key": {"site/name"}, "source": {`"Umono"`}}),
		htmx("action-context-create-invalid", http.MethodPost, "/admin/context",
			url.Values{"key": {"Bad Key"}, "source": {"1"}}),
		htmx("action-context-preview", http.MethodPost, "/admin/context/preview",
			url.Values{"key": {"site/name"}, "source": {`"Umono CMS"`}}),
		htmx("action-context-update", http.MethodPut, "/admin/context/2",
			url.Values{"key": {"site/name"}, "source": {`"Umono CMS"`}}),
		htmx("action-context-delete", http.MethodDelete, "/admin/context/2", nil),
		htmx("action-storage-create-invalid", http.MethodPost, "/admin/settings/storage",
			url.Values{"name": {""}, "endpoint": {""}, "region": {""}, "bucket": {""}, "access_key": {""}, "secret_key": {""}}),
		// The endpoint refuses the connection, so the storage test fails the same way without the network.
		htmx("action-storage-create", http.MethodPost, "/admin/settings/storage",
			url.Values{"name": {"Bucket"}, "endpoint": {"http://127.0.0.1:1"}, "region": {"us-east-1"}, "bucket": {"site"}, "access_key": {"key"}, "secret_key": {"secret"}}),
		htmx("action-option-language-invalid", http.MethodPost, "/admin/options/language",
			url.Values{"language": {"xx"}}),
		htmx("action-option-language", http.MethodPost, "/admin/options/language",
			url.Values{"language": {"en"}}),
		htmx("action-option-robots-txt", http.MethodPost, "/admin/options/robots-txt",
			url.Values{"content": {"User-agent: *\nDisallow: /admin"}}),
		htmx("action-option-site-url", http.MethodPost, "/admin/options/site-url",
			url.Values{"site_url": {"https://example.org"}}),
		htmx("action-option-site-url-invalid", http.MethodPost, "/admin/options/site-url",
			url.Values{"site_url": {"not a url"}}),
		htmx("action-option-upload-limit", http.MethodPost, "/admin/options/local-storage-image-upload-limit",
			url.Values{"limit_mb": {"5"}}),
		htmx("action-option-upload-limit-invalid", http.MethodPost, "/admin/options/local-storage-image-upload-limit",
			url.Values{"limit_mb": {"abc"}}),
		htmx("action-option-updates", http.MethodPost, "/admin/options/updates",
			url.Values{"checks_enabled": {"1"}, "check_interval_hours": {"24"}, "auto_apply_minors": {"1"}}),
		htmx("action-option-updates-checks-off", http.MethodPost, "/admin/options/updates",
			url.Values{"check_interval_hours": {"6"}}),
		// The interval is refused, so the form keeps the settings of the request before.
		htmx("action-option-updates-invalid", http.MethodPost, "/admin/options/updates",
			url.Values{"checks_enabled": {"1"}, "check_interval_hours": {"7"}, "auto_apply_patches": {"1"}}),
		htmx("action-job-retry-missing", http.MethodPost, "/admin/system/jobs/999/retry", nil),
		htmx("action-job-retry-bad-id", http.MethodPost, "/admin/system/jobs/abc/retry", nil),
		htmx("action-theme-activate-unknown", http.MethodPost, "/admin/settings/themes/activate",
			url.Values{"path": {"acme/missing/0.1.0"}}),
		htmx("action-theme-pages-bad-contract", http.MethodGet, "/admin/settings/themes/pages?contract=bad", nil),
		htmx("action-media-alias", http.MethodPut, "/admin/media/:id/alias",
			url.Values{"alias": {"seed-alias"}}),
		htmx("action-media-list", http.MethodGet, "/admin/media/list?offset=0&active=seed-media", nil),
		htmx("action-media-upload-no-file", http.MethodPost, "/admin/media", url.Values{"alias": {"x"}}),
		{name: "action-media-upload-no-file-json", method: http.MethodPost, path: "/admin/media",
			form: url.Values{"alias": {"x"}}, htmx: true, signedIn: true, header: mediaJSON},
		{name: "action-media-upload-bad-storage-json", method: http.MethodPost, path: "/admin/media",
			form: url.Values{"storage_id": {"missing"}}, htmx: true, signedIn: true, header: mediaJSON},
		{name: "action-media-upload", method: http.MethodPost, path: "/admin/media",
			form: url.Values{"alias": {"photo"}}, file: &adminFile{field: "file", name: "photo.png", content: upload},
			htmx: true, signedIn: true},
		htmx("action-media-presign-local", http.MethodPost, "/admin/media/presign",
			url.Values{"storage_id": {"local"}, "original_name": {"a.png"}, "mime_type": {"image/png"}, "size": {"10"}, "hash": {"abc"}}),
		htmx("action-media-complete-unknown", http.MethodPost, "/admin/media/complete",
			url.Values{"token": {"missing"}}),
		htmx("action-media-confirm-unknown", http.MethodPost, "/admin/media/confirm",
			url.Values{"token": {"missing"}}),
		htmx("action-media-cancel-unknown", http.MethodPost, "/admin/media/cancel",
			url.Values{"token": {"missing"}}),
		htmx("action-media-delete", http.MethodDelete, "/admin/media/:id", nil),
		htmx("action-media-delete-missing", http.MethodDelete, "/admin/media/missing", nil),
		htmx("action-storage-delete-missing", http.MethodDelete, "/admin/settings/storage/missing", nil),
	})
}
