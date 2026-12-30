package main

import (
	"bytes"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// emptyCounter sends wrong passwords until the counter is empty and stays so
// for more than 3 seconds: an attempt comes back every 6 seconds. It returns
// the response of the login that was refused and its body.
func emptyCounter(t *testing.T, app http.Handler, cookie string) (*http.Response, string) {
	t.Helper()

	form := url.Values{"username": {testAdminUsername}, "password": {"wrong"}}

	deadline := time.Now().Add(30 * time.Second)
	for {
		res, body := sendForm(t, app, http.MethodPost, "/login", cookie, form)
		if res.StatusCode == http.StatusTooManyRequests {
			seconds, err := strconv.Atoi(res.Header.Get("Retry-After"))
			if err != nil {
				t.Fatalf("parse the Retry-After header: %v", err)
			}
			if seconds >= 4 {
				return res, body
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the counter did not become empty")
		}
	}
}

// browserCookie returns the cookie that recognizes the browser that res comes
// from.
func browserCookie(t *testing.T, res *http.Response) *http.Cookie {
	t.Helper()

	for _, c := range res.Cookies() {
		if c.Name == "known_browser" {
			return c
		}
	}
	t.Fatalf("no browser cookie, status %d", res.StatusCode)
	return nil
}

// TestLoginOverTheLimit: a login with too many attempts is refused, and it
// sets no cookie.
func TestLoginOverTheLimit(t *testing.T) {
	app, _ := newTestApp(t)

	res, body := emptyCounter(t, app, "")

	seconds, err := strconv.Atoi(res.Header.Get("Retry-After"))
	if err != nil {
		t.Fatalf("parse the Retry-After header: %v", err)
	}
	if seconds < 1 || seconds > 6 {
		t.Errorf("Retry-After = %d, want it between 1 and 6", seconds)
	}
	if got := res.Header.Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("Content-Type = %q, want %q", got, "text/html; charset=utf-8")
	}
	want := "Too many sign-in attempts. Wait a few seconds and try again. If this continues, use a browser you have signed in with before."
	if !strings.Contains(body, want) {
		t.Errorf("the body %q does not contain %q", body, want)
	}

	res, _ = sendForm(t, app, http.MethodPost, "/login", "", loginForm())
	if res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("the login status = %d, want %d", res.StatusCode, http.StatusTooManyRequests)
	}
	if cookies := res.Cookies(); len(cookies) != 0 {
		t.Errorf("the login set the cookies %v, want none", cookies)
	}
}

// TestBrowserCookie: the cookie that recognizes a browser is set for the path
// of the login and lasts a year.
func TestBrowserCookie(t *testing.T) {
	for name, env := range map[string]string{"outside prod": "", "prod": "prod"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("APP_ENV", env)
			app, _ := newTestApp(t)

			res, _ := sendForm(t, app, http.MethodPost, "/login", "", loginForm())
			c := browserCookie(t, res)

			if c.Path != "/login" || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.MaxAge != 31536000 || c.Secure != (env == "prod") {
				t.Errorf("browser cookie = %q, want Path=/login, Max-Age=31536000, HttpOnly, SameSite=Strict and Secure only in prod", c.String())
			}
		})
	}
}

// TestLoginRecognizesABrowserAfterLogout: a browser that has signed in before
// is still recognized after it signs out: its login is not refused when the
// counter of the unknown browsers is empty.
func TestLoginRecognizesABrowserAfterLogout(t *testing.T) {
	app, _ := newTestApp(t)

	res, _ := sendForm(t, app, http.MethodPost, "/login", "", loginForm())
	session := sessionCookie(t, res)
	browser := browserCookie(t, res)

	res, _ = sendForm(t, app, http.MethodPost, "/admin/logout", session.Name+"="+session.Value, nil)
	for _, c := range res.Cookies() {
		if c.Name == "known_browser" {
			t.Errorf("the logout set the cookie %q, want none", c.String())
		}
	}

	emptyCounter(t, app, "")

	res, _ = sendForm(t, app, http.MethodPost, "/login", "", loginForm())
	if res.StatusCode != http.StatusTooManyRequests {
		t.Errorf("the login without a cookie: status = %d, want %d", res.StatusCode, http.StatusTooManyRequests)
	}

	res, _ = sendForm(t, app, http.MethodPost, "/login", browser.Name+"="+browser.Value, loginForm())
	if got := res.Header.Get("HX-Redirect"); got != "/admin" {
		t.Errorf("the login with the browser cookie: HX-Redirect = %q, want %q", got, "/admin")
	}
}

// TestLoginRecognizesABrowserAfterARestart: a browser that has signed in
// before is still recognized after a restart of Umono: its login is not
// refused when the counter of the unknown browsers is empty.
func TestLoginRecognizesABrowserAfterARestart(t *testing.T) {
	app, db := newTestApp(t)

	res, _ := sendForm(t, app, http.MethodPost, "/login", "", loginForm())
	browser := browserCookie(t, res)

	app = rebuildApp(t, db)

	emptyCounter(t, app, "")

	res, _ = sendForm(t, app, http.MethodPost, "/login", browser.Name+"="+browser.Value, loginForm())
	if got := res.Header.Get("HX-Redirect"); got != "/admin" {
		t.Errorf("the login with the browser cookie: HX-Redirect = %q, want %q", got, "/admin")
	}
}

// TestUmonoKeysDependOnTheSecret: the keys that Umono derives from
// UMONO_SECRET are the same every time and depend on the secret.
func TestUmonoKeysDependOnTheSecret(t *testing.T) {
	first, err := newUmonoKeys(testUmonoSecret)
	if err != nil {
		t.Fatalf("new keys: %v", err)
	}
	second, err := newUmonoKeys(testUmonoSecret)
	if err != nil {
		t.Fatalf("new keys: %v", err)
	}

	if len(first.browsers) != 32 {
		t.Errorf("the browsers key has %d bytes, want 32", len(first.browsers))
	}
	if !bytes.Equal(first.browsers, second.browsers) {
		t.Errorf("the browsers key is %x, want %x", second.browsers, first.browsers)
	}

	other, err := newUmonoKeys(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatalf("new keys: %v", err)
	}
	if bytes.Equal(first.browsers, other.browsers) {
		t.Errorf("the browsers key is %x, want it to depend on the secret", first.browsers)
	}

	secret, err := hex.DecodeString(testUmonoSecret)
	if err != nil {
		t.Fatalf("decode the secret: %v", err)
	}
	if bytes.Equal(first.browsers, secret) {
		t.Errorf("the browsers key is the secret itself, want a key derived from it")
	}
}
