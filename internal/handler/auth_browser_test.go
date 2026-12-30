package handler

import (
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/umono-cms/umono/internal/credentials"
	"github.com/umono-cms/umono/internal/login"
)

// TestLoginKeepsTheIDOfTheBrowser checks that the login keeps the ID of the
// browser that signs in again, so it is recognized for another year.
func TestLoginKeepsTheIDOfTheBrowser(t *testing.T) {
	setLimitEnv(t)

	synctest.Test(t, func(t *testing.T) {
		l := newLimitedLogin()

		res := l.post("secret")
		if !signedIn(res) {
			t.Fatalf("first login: status = %d, redirect = %q, want it to sign in",
				res.StatusCode, res.Header.Get("HX-Redirect"))
		}
		first := findCookie(t, res.Cookies(), login.CookieName)

		time.Sleep(200 * 24 * time.Hour)

		res = l.post("secret", first)
		if !signedIn(res) {
			t.Fatalf("second login: status = %d, redirect = %q, want it to sign in",
				res.StatusCode, res.Header.Get("HX-Redirect"))
		}
		second := findCookie(t, res.Cookies(), login.CookieName)

		firstID := strings.SplitN(first.Value, ".", 2)[0]
		secondID := strings.SplitN(second.Value, ".", 2)[0]
		if secondID != firstID {
			t.Errorf("the second cookie %q has the ID %q, want %q", second.Value, secondID, firstID)
		}
		if second.MaxAge != 31536000 {
			t.Errorf("the second cookie %q has the max age %d, want 31536000", second.Value, second.MaxAge)
		}

		time.Sleep(200 * 24 * time.Hour)

		// The first cookie has expired, so its browser is unknown now and
		// shares the counter of the attempts with the browsers that send no
		// cookie at all.
		limited := false
		for i := range 11 {
			res = l.post("wrong")
			bodyOf(t, res)
			if res.StatusCode == http.StatusTooManyRequests {
				limited = true
				break
			}
			if res.StatusCode != http.StatusOK {
				t.Fatalf("attempt %d: status = %d, want 200", i+1, res.StatusCode)
			}
		}
		if !limited {
			t.Fatal("the attempts of the browsers without a cookie are not limited")
		}

		res = l.post("secret", first)
		bodyOf(t, res)
		if res.StatusCode != http.StatusTooManyRequests {
			t.Errorf("login with the expired cookie: status = %d, want 429", res.StatusCode)
		}

		res = l.post("secret", second)
		bodyOf(t, res)
		if !signedIn(res) {
			t.Errorf("login with the second cookie: status = %d, redirect = %q, want it to sign in",
				res.StatusCode, res.Header.Get("HX-Redirect"))
		}
	})
}

// TestLoginTakesAnUnknownCookieAsNone checks that the login takes a cookie of
// an unknown browser as none at all, so its attempts are counted with those
// of the browsers that send no cookie.
func TestLoginTakesAnUnknownCookieAsNone(t *testing.T) {
	setLimitEnv(t)

	cases := []struct {
		name  string
		value func(t *testing.T, valid *http.Cookie) string
	}{
		{
			name: "changed",
			value: func(t *testing.T, valid *http.Cookie) string {
				last := valid.Value[len(valid.Value)-1]
				other := byte('a')
				if last == 'a' {
					other = 'b'
				}
				return valid.Value[:len(valid.Value)-1] + string(other)
			},
		},
		{
			name: "expired",
			value: func(t *testing.T, valid *http.Cookie) string {
				time.Sleep(login.Lifetime)
				return valid.Value
			},
		},
		{
			name: "another key",
			value: func(t *testing.T, _ *http.Cookie) string {
				_, hash, err := credentials.LoadHashes()
				if err != nil {
					t.Fatal(err)
				}
				return login.NewBrowsers([]byte("another"), false).Cookie("", hash).Value
			},
		},
		{
			name: "another password",
			value: func(t *testing.T, _ *http.Cookie) string {
				return login.NewBrowsers([]byte(limitKey), false).Cookie("", []byte("another hash")).Value
			},
		},
		{
			name: "unreadable",
			value: func(t *testing.T, _ *http.Cookie) string {
				return "x"
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newLimitedLogin()

				res := l.post("secret")
				if !signedIn(res) {
					t.Fatalf("login: status = %d, redirect = %q, want it to sign in",
						res.StatusCode, res.Header.Get("HX-Redirect"))
				}
				valid := findCookie(t, res.Cookies(), login.CookieName)

				unknown := &http.Cookie{Name: login.CookieName, Value: tc.value(t, valid)}

				res = l.post("secret", unknown)
				if !signedIn(res) {
					t.Fatalf("login with the unknown cookie: status = %d, redirect = %q, want it to sign in",
						res.StatusCode, res.Header.Get("HX-Redirect"))
				}
				bodyOf(t, res)

				given := findCookie(t, res.Cookies(), login.CookieName)
				if given.Value == unknown.Value {
					t.Errorf("the cookie of the browser is %q, want another value", given.Value)
				}

				limited := false
				for i := range 11 {
					res = l.post("wrong", unknown)
					bodyOf(t, res)
					if res.StatusCode == http.StatusTooManyRequests {
						limited = true
						break
					}
					if res.StatusCode != http.StatusOK {
						t.Fatalf("attempt %d: status = %d, want 200", i+1, res.StatusCode)
					}
				}
				if !limited {
					t.Fatal("the attempts with the unknown cookie are not limited")
				}

				res = l.post("secret")
				bodyOf(t, res)
				if res.StatusCode != http.StatusTooManyRequests {
					t.Errorf("login without a cookie: status = %d, want 429", res.StatusCode)
				}
			})
		})
	}
}
