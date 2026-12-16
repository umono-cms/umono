package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// adminRedirect sends GET /admin with cookie and returns where it is
// redirected.
func adminRedirect(t *testing.T, app http.Handler, cookie string) string {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.Header.Set("Cookie", cookie)
	return serve(t, app, req).Header.Get("Location")
}

// sessionCookie returns the session cookie that res sets.
func sessionCookie(t *testing.T, res *http.Response) *http.Cookie {
	t.Helper()

	for _, c := range res.Cookies() {
		if c.Name == "session_id" {
			return c
		}
	}
	t.Fatalf("no session cookie, status %d", res.StatusCode)
	return nil
}

// loginForm is the form of a login with the credentials of the test admin.
func loginForm() url.Values {
	return url.Values{"username": {testAdminUsername}, "password": {testAdminPassword}}
}

func TestLoginGivesANewSessionID(t *testing.T) {
	app, _ := newTestApp(t)
	first := loginCookie(t, app)

	res, _ := sendForm(t, app, http.MethodPost, "/login", first, loginForm())
	c := sessionCookie(t, res)
	second := c.Name + "=" + c.Value

	if second == first {
		t.Fatal("the login kept the session ID the request came with")
	}
	if got := adminRedirect(t, app, first); got != "/admin/login" {
		t.Errorf("GET /admin with the old cookie: redirected to %q, want /admin/login", got)
	}
	if got := adminRedirect(t, app, second); got == "/admin/login" {
		t.Error("GET /admin with the new cookie: redirected to /admin/login, want the admin")
	}
}

func TestLogoutEndsTheSession(t *testing.T) {
	app, _ := newTestApp(t)
	cookie := loginCookie(t, app)

	res, _ := sendForm(t, app, http.MethodPost, "/admin/logout", cookie, nil)
	if got := res.Header.Get("HX-Redirect"); got != "/admin/login" {
		t.Fatalf("logout: HX-Redirect = %q, want /admin/login", got)
	}
	if c := sessionCookie(t, res); c.Value != "" || c.MaxAge >= 0 {
		t.Errorf("logout cookie = %q, want it removed", c.String())
	}

	if got := adminRedirect(t, app, cookie); got != "/admin/login" {
		t.Errorf("GET /admin with the old cookie: redirected to %q, want /admin/login", got)
	}
}

func TestSessionCookie(t *testing.T) {
	for name, env := range map[string]string{"outside prod": "", "prod": "prod"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("APP_ENV", env)
			app, _ := newTestApp(t)

			res, _ := sendForm(t, app, http.MethodPost, "/login", "", loginForm())
			c := sessionCookie(t, res)

			if c.Path != "/admin" || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.MaxAge != 259200 || c.Secure != (env == "prod") {
				t.Errorf("session cookie = %q, want Path=/admin, Max-Age=259200, HttpOnly, SameSite=Strict and Secure only in prod", c.String())
			}
		})
	}
}
