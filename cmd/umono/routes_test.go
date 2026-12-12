package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	umonocrypto "github.com/umono-cms/crypto"
	"github.com/umono-cms/umono/internal/credentials"
	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/sqlite"
	"github.com/umono-cms/umono/internal/theme"
	"gorm.io/gorm"
)

const (
	testAdminUsername = "admin"
	testAdminPassword = "password"
	testUmonoSecret   = "2b7e151628aed2a6abf7158809cf4f3c762e7160f38b4da56a784d9045190cfe"
)

// newTestApp builds the app in a temporary working directory with an empty
// database and the admin credentials testAdminUsername and testAdminPassword.
func newTestApp(t *testing.T) (*fiber.App, *gorm.DB) {
	t.Chdir(t.TempDir())

	for _, kv := range []struct{ key, value string }{
		{credentials.HashedUsernameEnvKey, testAdminUsername},
		{credentials.HashedPasswordEnvKey, testAdminPassword},
	} {
		h, err := credentials.Hash(kv.value)
		if err != nil {
			t.Fatalf("hash %s: %v", kv.key, err)
		}
		t.Setenv(kv.key, credentials.Encode(h))
	}

	t.Setenv("SESSION_DRIVER", "")

	db, err := gorm.Open(sqlite.Open("umono.db"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	secret := newTestSecret(t)

	app, err := newApp(db, secret, "", theme.RegistryURL)
	if err != nil {
		t.Fatalf("new app: %v", err)
	}

	return app, db
}

// newTestSecret returns the secret of the test umono key.
func newTestSecret(t *testing.T) *umonocrypto.Secret {
	t.Helper()

	key, err := umonocrypto.ParseHexString(testUmonoSecret)
	if err != nil {
		t.Fatalf("parse hex: %v", err)
	}

	secret, err := umonocrypto.New(key, []byte("umono-secrets"))
	if err != nil {
		t.Fatalf("new secret: %v", err)
	}

	return secret
}

// The favicon table comes with the automatic migration at startup.
func TestNewAppMigratesTheFaviconTable(t *testing.T) {
	_, db := newTestApp(t)
	if !db.Migrator().HasTable(&models.Favicon{}) {
		t.Fatal("newApp did not create the favicons table")
	}
}

// TestFaviconRouteWithoutAFavicon checks that /favicon.ico does not fall to /:slug? and render the 404 page of the site.
func TestFaviconRouteWithoutAFavicon(t *testing.T) {
	app, _ := newTestApp(t)

	req := httptest.NewRequest(http.MethodGet, "/favicon.ico", nil)
	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("got status %d, want %d", res.StatusCode, http.StatusNotFound)
	}

	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if len(body) != 0 {
		t.Fatalf("got body %q, want empty", string(body))
	}
}

// TestFaviconRouteServesTheFaviconLoadedAtStartup: the favicon is read from the database when the app starts.
func TestFaviconRouteServesTheFaviconLoadedAtStartup(t *testing.T) {
	_, db := newTestApp(t)

	content := []byte("\x89PNG\r\n\x1a\nfavicon")
	if result := db.Create(&models.Favicon{
		ID:          models.FaviconID,
		Content:     content,
		ContentType: "image/png",
		SHA256:      "cafe",
	}); result.Error != nil {
		t.Fatalf("create favicon: %v", result.Error)
	}

	app, err := newApp(db, newTestSecret(t), "", theme.RegistryURL)
	if err != nil {
		t.Fatalf("new app: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/favicon.ico", nil)
	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		t.Fatalf("got status %d, want %d", res.StatusCode, http.StatusOK)
	}

	if got := res.Header.Get("Content-Type"); got != "image/png" {
		t.Fatalf("got Content-Type %q, want %q", got, "image/png")
	}

	if got, want := res.Header.Get("ETag"), strconv.Quote("cafe"); got != want {
		t.Fatalf("got ETag %q, want %q", got, want)
	}

	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if !bytes.Equal(body, content) {
		t.Fatalf("got body %q, want %q", string(body), string(content))
	}
}

// getPage requests path and returns the body it answers with. It does not
// follow the redirects. It fails unless the status is 200 or 404.
func getPage(t *testing.T, app *fiber.App, path, cookie string) string {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, path, nil)
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("%s: test: %v", path, err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		t.Fatalf("%s: read body: %v", path, err)
	}
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNotFound {
		t.Fatalf("%s: got status %d, want %d or %d", path, res.StatusCode, http.StatusOK, http.StatusNotFound)
	}
	return string(body)
}

// faviconPages returns the body of every full page of the site and of the
// admin, by path. The pages of the admin need a session, so it signs in.
func faviconPages(t *testing.T, app *fiber.App) map[string]string {
	t.Helper()

	pages := map[string]string{}

	for _, path := range []string{"/", "/missing", "/admin/login"} {
		pages[path] = getPage(t, app, path, "")
	}

	cookie := loginCookie(t, app)
	for _, path := range []string{"/admin/site-pages/new", "/admin/media", "/admin/settings/general", "/admin/system/jobs", "/admin/context/new"} {
		pages[path] = getPage(t, app, path, cookie)
	}

	return pages
}

// TestTemplatesWithoutAFaviconHaveNoIconLink: without a favicon, no full page
// links one.
func TestTemplatesWithoutAFaviconHaveNoIconLink(t *testing.T) {
	app, _ := newTestApp(t)

	for path, body := range faviconPages(t, app) {
		if !strings.Contains(body, "<head>") {
			t.Errorf("%s: the body has no <head>", path)
			continue
		}
		if strings.Contains(body, `rel="icon"`) {
			t.Errorf("%s: the body links an icon", path)
		}
	}
}

// TestTemplatesLinkTheFavicon: with a favicon, every full page links it in its
// head.
func TestTemplatesLinkTheFavicon(t *testing.T) {
	_, db := newTestApp(t)

	content := []byte("\x89PNG\r\n\x1a\nfavicon")
	if result := db.Create(&models.Favicon{
		ID:          models.FaviconID,
		Content:     content,
		ContentType: "image/png",
		SHA256:      "cafe",
	}); result.Error != nil {
		t.Fatalf("create favicon: %v", result.Error)
	}

	app, err := newApp(db, newTestSecret(t), "", theme.RegistryURL)
	if err != nil {
		t.Fatalf("new app: %v", err)
	}

	link := `<link rel="icon" href="/favicon.ico?v=cafe">`
	for path, body := range faviconPages(t, app) {
		i := strings.Index(body, link)
		if i < 0 {
			t.Errorf("%s: the body does not link the favicon", path)
			continue
		}
		j := strings.Index(body, "</head>")
		if j < 0 {
			t.Errorf("%s: the body has no </head>", path)
			continue
		}
		if i > j {
			t.Errorf("%s: the link to the favicon comes after </head>", path)
		}
	}
}

// loginCookie signs in and returns the session cookie as a Cookie header value.
func loginCookie(t *testing.T, app *fiber.App) string {
	form := url.Values{"username": {testAdminUsername}, "password": {testAdminPassword}}
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")

	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("login request: %v", err)
	}

	for _, c := range res.Cookies() {
		if c.Name == "session_id" {
			return c.Name + "=" + c.Value
		}
	}
	t.Fatalf("login did not set a session cookie, status %d", res.StatusCode)
	return ""
}

// seedContent stores a page, a global, a media and a site context in db and
// returns the value of the :id parameter of each admin route prefix.
func seedContent(t *testing.T, db *gorm.DB) map[string]string {
	page := models.SitePage{Name: "Home", Slug: "home", Content: "Hello {{ GREETING }}", Enabled: true}
	if result := db.Create(&page); result.Error != nil {
		t.Fatalf("create page: %v", result.Error)
	}

	component := models.Component{Name: "GREETING", Content: "Hi"}
	if result := db.Create(&component); result.Error != nil {
		t.Fatalf("create component: %v", result.Error)
	}

	var storage models.Storage
	if result := db.First(&storage); result.Error != nil {
		t.Fatalf("load default storage: %v", result.Error)
	}

	media := models.Media{ID: "seed-media", StorageID: storage.ID, OriginalName: "seed.png", PathKey: "seed.png", MimeType: "image/png", Size: 1, Hash: "seed"}
	if result := db.Create(&media); result.Error != nil {
		t.Fatalf("create media: %v", result.Error)
	}

	siteContext := models.SiteContext{Key: "site/count", Source: "42"}
	if result := db.Create(&siteContext); result.Error != nil {
		t.Fatalf("create site context: %v", result.Error)
	}

	return map[string]string{
		"/admin/site-pages/":       strconv.FormatUint(uint64(page.ID), 10),
		"/admin/components/":       strconv.FormatUint(uint64(component.ID), 10),
		"/admin/media/":            media.ID,
		"/admin/settings/storage/": storage.ID,
		"/admin/context/":          strconv.FormatUint(uint64(siteContext.ID), 10),
	}
}

// skippedRoutes are the admin GET routes the test does not render, with the
// reason.
var skippedRoutes = map[string]string{
	"/admin/login":                        "rendered signed out at the end of the test",
	"/admin/media/pending/:token/preview": "needs a pending upload",
}

// get requests path and follows the redirects. It returns the last status and
// body.
func get(t *testing.T, app *fiber.App, path, cookie string, htmx bool) (int, string) {
	t.Helper()
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		if htmx {
			req.Header.Set("HX-Request", "true")
		}
		res, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("%s: test: %v", path, err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatalf("%s: read body: %v", path, err)
		}
		if res.StatusCode >= 300 && res.StatusCode < 400 && res.Header.Get("Location") != "" {
			path = res.Header.Get("Location")
			continue
		}
		return res.StatusCode, string(body)
	}
	t.Fatalf("%s: too many redirects", path)
	return 0, ""
}

// routePath fills the :id parameter of an admin route from ids, which maps a
// route prefix to the value. It reports false if the route has another
// parameter or no value.
func routePath(route string, ids map[string]string) (string, bool) {
	i := strings.Index(route, ":")
	if i < 0 {
		return route, true
	}
	if !strings.HasPrefix(route[i:], ":id") {
		return "", false
	}
	id, ok := ids[route[:i]]
	if !ok {
		return "", false
	}
	path := route[:i] + id + route[i+len(":id"):]
	if strings.Contains(path, ":") {
		return "", false
	}
	return path, true
}

// checkRender reports a status that is not 2xx and a template error in body.
func checkRender(t *testing.T, name string, status int, body string) {
	t.Helper()
	if status < 200 || status > 299 {
		t.Errorf("%s: status %d", name, status)
	}
	if i := strings.Index(body, "template:"); i >= 0 {
		t.Errorf("%s: template error: %s", name, body[i:min(len(body), i+200)])
	}
}

func TestAdminRoutesRender(t *testing.T) {
	app, db := newTestApp(t)
	ids := seedContent(t, db)
	cookie := loginCookie(t, app)

	for _, route := range app.GetRoutes(true) {
		if route.Method != http.MethodGet || !strings.HasPrefix(route.Path, "/admin") {
			continue
		}
		if reason, ok := skippedRoutes[route.Path]; ok {
			t.Logf("skip %s: %s", route.Path, reason)
			continue
		}
		path, ok := routePath(route.Path, ids)
		if !ok {
			t.Errorf("%s: no value for its parameters", route.Path)
			continue
		}
		status, body := get(t, app, path, cookie, true)
		checkRender(t, path+" (htmx)", status, body)
		status, body = get(t, app, path, cookie, false)
		// OnlyHTMX answers a full page request with 404.
		if status == http.StatusNotFound {
			continue
		}
		checkRender(t, path+" (full page)", status, body)
	}

	status, body := get(t, app, "/admin/login", "", false)
	checkRender(t, "/admin/login", status, body)
}
