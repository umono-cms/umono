package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/repository"
	"github.com/umono-cms/umono/internal/service"
	"gorm.io/gorm"
)

// newAdminAPIUpdatesApp builds the app of the given version in a temporary
// working directory and returns it with its database.
func newAdminAPIUpdatesApp(t *testing.T, version string) (*umonoApp, *gorm.DB) {
	t.Helper()

	oldVersion := umono.Version
	umono.Version = version
	t.Cleanup(func() {
		umono.Version = oldVersion
	})

	return newTestApp(t)
}

// createAdminAPIToken creates a token of the Admin API with the scope
// updates:read in db and returns the token and its row.
func createAdminAPIToken(t *testing.T, db *gorm.DB) (string, models.AdminAPIToken) {
	t.Helper()

	token, row, err := service.NewAdminAPITokenService(repository.NewAdminAPITokenRepository(db)).Create(service.AdminAPITokenInput{
		Name:   "Monitor",
		Scopes: []string{service.AdminAPIScopeUpdatesRead},
		Expiry: service.AdminAPITokenExpiry1Year,
	})
	if err != nil {
		t.Fatalf("create the token of the Admin API: %v", err)
	}

	return token, row
}

// getAdminAPI sends GET path with the given Authorization and Cookie
// headers, each only when it is not "", and returns the response.
func getAdminAPI(t *testing.T, app http.Handler, path, authorization, cookie string) *http.Response {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, path, nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}

	return serve(t, app, req)
}

// TestAdminAPIUpdatesWithoutAToken checks that the requests without a token
// of the Admin API are refused with 401.
func TestAdminAPIUpdatesWithoutAToken(t *testing.T) {
	app, _ := newAdminAPIUpdatesApp(t, "0.11.2")

	cookie := loginCookie(t, app)

	for _, tc := range []struct {
		name          string
		path          string
		authorization string
		cookie        string
	}{
		{name: "no header", path: "/_api/admin/v1/updates"},
		{name: "session cookie", path: "/_api/admin/v1/updates", cookie: cookie},
		{name: "basic", path: "/_api/admin/v1/updates", authorization: "Basic YWRtaW46cGFzc3dvcmQ="},
		{name: "empty bearer", path: "/_api/admin/v1/updates", authorization: "Bearer "},
		{name: "unknown path", path: "/_api/admin/v1/unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := getAdminAPI(t, app, tc.path, tc.authorization, tc.cookie)
			readBody(t, res)

			if res.StatusCode != http.StatusUnauthorized {
				t.Fatalf("got status %d, want %d", res.StatusCode, http.StatusUnauthorized)
			}
			if got, want := res.Header.Get("WWW-Authenticate"), "Bearer"; got != want {
				t.Fatalf("got WWW-Authenticate %q, want %q", got, want)
			}
		})
	}
}

// TestAdminAPIUpdatesWithAnInvalidToken checks that the requests with a
// token that is not recognized, was revoked or has expired are refused with
// 401.
func TestAdminAPIUpdatesWithAnInvalidToken(t *testing.T) {
	app, db := newAdminAPIUpdatesApp(t, "0.11.2")

	unknown := "umono_" + strings.Repeat("0", 64)

	revokedToken, revokedRow := createAdminAPIToken(t, db)
	if err := service.NewAdminAPITokenService(repository.NewAdminAPITokenRepository(db)).Revoke(revokedRow.ID); err != nil {
		t.Fatalf("revoke the token of the Admin API: %v", err)
	}

	expiredToken, expiredRow := createAdminAPIToken(t, db)
	if result := db.Model(&models.AdminAPIToken{}).Where("id = ?", expiredRow.ID).
		Update("expires_at", time.Now().Add(-time.Minute)); result.Error != nil {
		t.Fatalf("expire the token of the Admin API: %v", result.Error)
	}

	for _, tc := range []struct {
		name          string
		authorization string
	}{
		{name: "unknown", authorization: "Bearer " + unknown},
		{name: "revoked", authorization: "Bearer " + revokedToken},
		{name: "expired", authorization: "Bearer " + expiredToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := getAdminAPI(t, app, "/_api/admin/v1/updates", tc.authorization, "")
			readBody(t, res)

			if res.StatusCode != http.StatusUnauthorized {
				t.Fatalf("got status %d, want %d", res.StatusCode, http.StatusUnauthorized)
			}
			if got, want := res.Header.Get("WWW-Authenticate"), `Bearer error="invalid_token"`; got != want {
				t.Fatalf("got WWW-Authenticate %q, want %q", got, want)
			}
		})
	}
}

// TestAdminAPIUpdatesWithoutTheScope checks that the requests with a token
// that does not carry the scope updates:read are refused with 403.
func TestAdminAPIUpdatesWithoutTheScope(t *testing.T) {
	app, db := newAdminAPIUpdatesApp(t, "0.11.2")

	token := "umono_" + strings.Repeat("a", 64)
	if result := db.Create(&models.AdminAPIToken{
		Name:      "Pages",
		Scopes:    "pages:read",
		TokenHash: service.HashAdminAPIToken(token),
		CreatedAt: time.Now(),
	}); result.Error != nil {
		t.Fatalf("create the token of the Admin API: %v", result.Error)
	}

	res := getAdminAPI(t, app, "/_api/admin/v1/updates", "Bearer "+token, "")
	readBody(t, res)

	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("got status %d, want %d", res.StatusCode, http.StatusForbidden)
	}
	if got, want := res.Header.Get("WWW-Authenticate"), `Bearer error="insufficient_scope", scope="updates:read"`; got != want {
		t.Fatalf("got WWW-Authenticate %q, want %q", got, want)
	}
}

// TestAdminAPIUpdatesWithAToken checks that a request with a token of the
// Admin API gets the status of the updates as JSON, and that the use of the
// token is recorded.
func TestAdminAPIUpdatesWithAToken(t *testing.T) {
	app, db := newAdminAPIUpdatesApp(t, "0.11.2")

	token, row := createAdminAPIToken(t, db)

	res := getAdminAPI(t, app, "/_api/admin/v1/updates", "Bearer "+token, "")
	body := readBody(t, res)

	if res.StatusCode != http.StatusOK {
		t.Fatalf("got status %d, want %d", res.StatusCode, http.StatusOK)
	}
	if got, want := res.Header.Get("Content-Type"), "application/json"; got != want {
		t.Fatalf("got Content-Type %q, want %q", got, want)
	}
	if !json.Valid([]byte(body)) {
		t.Fatalf("the body is not valid JSON:\n%s", body)
	}
	if got := res.Header.Get("WWW-Authenticate"); got != "" {
		t.Fatalf("got WWW-Authenticate %q, want none", got)
	}

	var stored models.AdminAPIToken
	if err := db.First(&stored, row.ID).Error; err != nil {
		t.Fatalf("load the token of the Admin API: %v", err)
	}
	if stored.LastUsedAt == nil {
		t.Fatal("the token of the Admin API has no last use")
	}

	lowerRes := getAdminAPI(t, app, "/_api/admin/v1/updates", "bearer "+token, "")
	readBody(t, lowerRes)
	if lowerRes.StatusCode != http.StatusOK {
		t.Fatalf("got status %d, want %d", lowerRes.StatusCode, http.StatusOK)
	}

	unknownRes := getAdminAPI(t, app, "/_api/admin/v1/unknown", "Bearer "+token, "")
	readBody(t, unknownRes)
	if unknownRes.StatusCode != http.StatusNotFound {
		t.Fatalf("got status %d, want %d", unknownRes.StatusCode, http.StatusNotFound)
	}
}
