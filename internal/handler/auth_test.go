package handler

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/umono-cms/umono/internal/session"
	"golang.org/x/crypto/bcrypt"
)

func TestLoginRegeneratesSessionID(t *testing.T) {
	setAuthEnv(t, "admin", "secret")

	store := session.NewMemoryStore(false)
	auth := NewAuthHandler(store)
	app := fiber.New()
	app.Post("/login", auth.Login)

	oldCookie := seedSession(t, store)
	oldID := oldCookie.Value

	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("username=admin&password=secret"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(oldCookie)

	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}

	newCookie := findCookie(t, resp.Cookies(), "session_id")
	newID := newCookie.Value
	if newID == oldID {
		t.Fatal("expected login to regenerate session id")
	}

	if _, ok, err := store.Username(oldID); err != nil || ok {
		t.Fatalf("expected old session id to be ended, ok = %v, err = %v", ok, err)
	}
	if got, ok, err := store.Username(newID); err != nil || !ok || got != "admin" {
		t.Fatalf("expected regenerated session id to be saved, got %q, ok = %v, err = %v", got, ok, err)
	}
}

func TestLoginRejectsUnusableCredentialHashes(t *testing.T) {
	cases := map[string]struct {
		hashedUsername, hashedPassword string
		username, password             string
	}{
		"hashes unset, empty credentials submitted": {"", "", "", ""},
		"hashes unset, real credentials submitted":  {"", "", "admin", "secret"},
		"only the username hash is set":             {validHash(t, "admin"), "", "admin", ""},
		"password hash is not a bcrypt hash":        {validHash(t, "admin"), base64.StdEncoding.EncodeToString([]byte("nope")), "admin", "nope"},
		"password hash is not base64":               {validHash(t, "admin"), "not-base64!!!", "admin", ""},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HASHED_USERNAME", tc.hashedUsername)
			t.Setenv("HASHED_PASSWORD", tc.hashedPassword)

			store := session.NewMemoryStore(false)
			auth := NewAuthHandler(store)
			app := fiber.New()
			app.Post("/login", auth.Login)

			body := "username=" + tc.username + "&password=" + tc.password
			req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}

			if redirect := resp.Header.Get("HX-Redirect"); redirect != "" {
				t.Fatalf("expected login to be refused, got redirect to %q", redirect)
			}
			for _, cookie := range resp.Cookies() {
				if cookie.Name == "session_id" && cookie.Value != "" {
					t.Fatal("expected login to be refused without issuing a session")
				}
			}
		})
	}
}

func validHash(t *testing.T, value string) string {
	t.Helper()

	hashed, err := bcrypt.GenerateFromPassword([]byte(value), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}

	return base64.StdEncoding.EncodeToString(hashed)
}

func TestLogoutDestroysSession(t *testing.T) {
	store := session.NewMemoryStore(false)
	auth := NewAuthHandler(store)
	app := fiber.New()
	app.Post("/logout", auth.Logout)

	cookie := seedSession(t, store)

	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	req.AddCookie(cookie)

	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected status 303, got %d", resp.StatusCode)
	}

	if _, ok, err := store.Username(cookie.Value); err != nil || ok {
		t.Fatalf("expected logout to end the session, ok = %v, err = %v", ok, err)
	}
	if removal := findCookie(t, resp.Cookies(), "session_id"); removal.Value != "" || removal.MaxAge >= 0 {
		t.Fatalf("expected logout to clear the cookie, got %q", removal.String())
	}
}

func TestLogoutRedirectsHTMXWithOK(t *testing.T) {
	store := session.NewMemoryStore(false)
	auth := NewAuthHandler(store)
	app := fiber.New()
	app.Post("/logout", auth.Logout)

	cookie := seedSession(t, store)

	req := httptest.NewRequest(http.MethodPost, "/logout", nil)
	req.Header.Set("HX-Request", "true")
	req.AddCookie(cookie)

	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
	if got := resp.Header.Get("HX-Redirect"); got != "/admin/login" {
		t.Fatalf("expected HX-Redirect /admin/login, got %q", got)
	}

	if _, ok, err := store.Username(cookie.Value); err != nil || ok {
		t.Fatalf("expected logout to end the session, ok = %v, err = %v", ok, err)
	}
}

func setAuthEnv(t *testing.T, username, password string) {
	t.Helper()

	hashedUsername, err := bcrypt.GenerateFromPassword([]byte(username), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("HASHED_USERNAME", base64.StdEncoding.EncodeToString(hashedUsername))
	t.Setenv("HASHED_PASSWORD", base64.StdEncoding.EncodeToString(hashedPassword))
}

// seedSession starts a session of admin in store and returns its cookie.
func seedSession(t *testing.T, store *session.Store) *http.Cookie {
	t.Helper()

	cookie, err := store.Login("", "admin")
	if err != nil {
		t.Fatal(err)
	}
	return cookie
}

func findCookie(t *testing.T, cookies []*http.Cookie, name string) *http.Cookie {
	t.Helper()

	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie
		}
	}

	t.Fatalf("expected %q cookie", name)
	return nil
}
