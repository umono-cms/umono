package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/service"
	"gorm.io/gorm"
)

// readBody reads the body of res and closes it.
func readBody(t *testing.T, res *http.Response) string {
	t.Helper()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read the body: %v", err)
	}
	if err := res.Body.Close(); err != nil {
		t.Fatalf("close the body: %v", err)
	}

	return string(body)
}

// newAdminAPIApp builds the app with the content of seedContent and the
// tokens of the Admin API, and returns it with the database and the values
// of the :id parameters. The dates of the tokens are fixed, because the
// admin interface shows them.
func newAdminAPIApp(t *testing.T) (*umonoApp, *gorm.DB, map[string]string) {
	t.Helper()

	app, db := newTestApp(t)
	ids := seedContent(t, db)

	uptimeKuma := models.AdminAPIToken{
		Name:      "Uptime Kuma",
		Scopes:    "updates:read",
		TokenHash: "hash-1",
		CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local),
	}
	lastUsedAt := time.Date(2026, 1, 3, 4, 5, 6, 0, time.Local)
	uptimeKuma.LastUsedAt = &lastUsedAt
	if result := db.Create(&uptimeKuma); result.Error != nil {
		t.Fatalf("create the Uptime Kuma token: %v", result.Error)
	}

	oldScript := models.AdminAPIToken{
		Name:      "Old script",
		Scopes:    "updates:read",
		TokenHash: "hash-2",
		CreatedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.Local),
	}
	oldScriptExpiresAt := time.Date(2025, 1, 31, 0, 0, 0, 0, time.Local)
	oldScript.ExpiresAt = &oldScriptExpiresAt
	if result := db.Create(&oldScript); result.Error != nil {
		t.Fatalf("create the Old script token: %v", result.Error)
	}

	cron := models.AdminAPIToken{
		Name:      "Cron",
		Scopes:    "updates:read",
		TokenHash: "hash-3",
		CreatedAt: time.Date(2026, 1, 5, 6, 7, 8, 0, time.Local),
	}
	cronExpiresAt := time.Date(2100, 1, 5, 6, 7, 8, 0, time.Local)
	cron.ExpiresAt = &cronExpiresAt
	if result := db.Create(&cron); result.Error != nil {
		t.Fatalf("create the Cron token: %v", result.Error)
	}

	ids["/admin/settings/admin-api/tokens/"] = strconv.FormatUint(uint64(oldScript.ID), 10)

	return app, db, ids
}

// TestAdminAPIPage pins the Admin API page with its tokens and the answers to
// creating and revoking them; update with -update.
func TestAdminAPIPage(t *testing.T) {
	responses := adminResponses(t)
	app, db, ids := newAdminAPIApp(t)

	checkAdminResponses(t, app, responses, ids, []adminRequest{
		{name: "settings-admin-api-tokens", method: http.MethodGet, path: "/admin/settings/admin-api", signedIn: true},
		{name: "action-admin-api-token-create-no-name", method: http.MethodPost, path: "/admin/settings/admin-api/tokens",
			form: url.Values{"name": {""}, "scopes": {"updates:read"}, "expiry": {"1y"}}, htmx: true, signedIn: true},
		{name: "action-admin-api-token-create-no-scope", method: http.MethodPost, path: "/admin/settings/admin-api/tokens",
			form: url.Values{"name": {"Monitor"}, "expiry": {"90d"}}, htmx: true, signedIn: true},
		{name: "action-admin-api-token-revoke", method: http.MethodDelete, path: "/admin/settings/admin-api/tokens/:id",
			htmx: true, signedIn: true},
		{name: "action-admin-api-token-revoke-missing", method: http.MethodDelete, path: "/admin/settings/admin-api/tokens/999",
			htmx: true, signedIn: true},
		{name: "action-admin-api-token-revoke-bad-id", method: http.MethodDelete, path: "/admin/settings/admin-api/tokens/abc",
			htmx: true, signedIn: true},
	})

	var count int64
	if err := db.Model(&models.AdminAPIToken{}).Count(&count).Error; err != nil {
		t.Fatalf("count the tokens: %v", err)
	}
	if count != 2 {
		t.Errorf("got %d tokens, want 2", count)
	}

	var oldScript int64
	if err := db.Model(&models.AdminAPIToken{}).Where("name = ?", "Old script").Count(&oldScript).Error; err != nil {
		t.Fatalf("count the Old script token: %v", err)
	}
	if oldScript != 0 {
		t.Errorf("got %d Old script tokens, want 0", oldScript)
	}
}

// TestAdminAPITokenIsShownOnce checks that the token is shown when it is
// created and never again.
func TestAdminAPITokenIsShownOnce(t *testing.T) {
	app, db := newTestApp(t)
	cookie := loginCookie(t, app)

	form := url.Values{"name": {"Uptime Kuma"}, "scopes": {"updates:read"}, "expiry": {"1y"}}
	req := httptest.NewRequest(http.MethodPost, "/admin/settings/admin-api/tokens", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	req.Header.Set("Cookie", cookie)

	res := serve(t, app, req)
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("got status %d, want %d", res.StatusCode, http.StatusOK)
	}

	token := regexp.MustCompile(`umono_[0-9a-f]{64}`).FindString(body)
	if token == "" {
		t.Fatalf("the response has no token:\n%s", body)
	}

	var rows []models.AdminAPIToken
	if err := db.Find(&rows).Error; err != nil {
		t.Fatalf("load the tokens: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d tokens, want 1", len(rows))
	}
	row := rows[0]
	if row.Name != "Uptime Kuma" {
		t.Errorf("got the name %q, want %q", row.Name, "Uptime Kuma")
	}
	if row.Scopes != "updates:read" {
		t.Errorf("got the scopes %q, want %q", row.Scopes, "updates:read")
	}
	if row.TokenHash != service.HashAdminAPIToken(token) {
		t.Errorf("got the hash %q, want %q", row.TokenHash, service.HashAdminAPIToken(token))
	}
	if row.ExpiresAt == nil {
		t.Error("the token has no expiry")
	}

	pageReq := httptest.NewRequest(http.MethodGet, "/admin/settings/admin-api", nil)
	pageReq.Header.Set("Cookie", cookie)

	pageRes := serve(t, app, pageReq)
	pageBody := readBody(t, pageRes)
	if !strings.Contains(pageBody, "Uptime Kuma") {
		t.Errorf("the page has no token:\n%s", pageBody)
	}
	if strings.Contains(pageBody, token) {
		t.Errorf("the page shows the token:\n%s", pageBody)
	}
}

// TestAdminAPIPageMarksTokensThatExpireSoon checks that the page marks only
// the tokens that expire soon.
func TestAdminAPIPageMarksTokensThatExpireSoon(t *testing.T) {
	app, db := newTestApp(t)
	cookie := loginCookie(t, app)

	soon := models.AdminAPIToken{
		Name:      "Soon",
		Scopes:    "updates:read",
		TokenHash: "hash-soon",
		CreatedAt: time.Now(),
	}
	soonExpiresAt := time.Now().AddDate(0, 0, 7)
	soon.ExpiresAt = &soonExpiresAt
	if result := db.Create(&soon); result.Error != nil {
		t.Fatalf("create the Soon token: %v", result.Error)
	}

	later := models.AdminAPIToken{
		Name:      "Later",
		Scopes:    "updates:read",
		TokenHash: "hash-later",
		CreatedAt: time.Now(),
	}
	laterExpiresAt := time.Now().AddDate(0, 0, 60)
	later.ExpiresAt = &laterExpiresAt
	if result := db.Create(&later); result.Error != nil {
		t.Fatalf("create the Later token: %v", result.Error)
	}

	req := httptest.NewRequest(http.MethodGet, "/admin/settings/admin-api", nil)
	req.Header.Set("Cookie", cookie)

	res := serve(t, app, req)
	body := readBody(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("got status %d, want %d", res.StatusCode, http.StatusOK)
	}

	if count := strings.Count(body, "Expires soon"); count != 1 {
		t.Errorf("got %d marks of a token that expires soon, want 1:\n%s", count, body)
	}
}
