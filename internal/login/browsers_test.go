package login

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

var (
	testKey  = []byte("the key of the tests")
	testHash = []byte("the hash of the password of the tests")
)

// TestCookieRecognizesTheBrowser checks that the cookie of a browser tells
// its ID and that a browser keeps its ID over the cookies.
func TestCookieRecognizesTheBrowser(t *testing.T) {
	b := NewBrowsers(testKey, false)

	cookie := b.Cookie("", testHash)

	id, ok := b.ID(cookie.Value, testHash)
	if !ok {
		t.Fatalf("the cookie %q is not recognized, want it recognized", cookie.Value)
	}
	if id == "" {
		t.Fatalf("the cookie %q has the empty ID, want an ID", cookie.Value)
	}

	// A cookie of the same browser keeps the ID.
	again := b.Cookie(id, testHash)

	got, ok := b.ID(again.Value, testHash)
	if !ok {
		t.Fatalf("the cookie %q is not recognized, want it recognized", again.Value)
	}
	if got != id {
		t.Errorf("the cookie %q has the ID %q, want %q", again.Value, got, id)
	}

	// Another browser gets another ID.
	other := b.Cookie("", testHash)

	otherID, ok := b.ID(other.Value, testHash)
	if !ok {
		t.Fatalf("the cookie %q is not recognized, want it recognized", other.Value)
	}
	if otherID == "" {
		t.Fatalf("the cookie %q has the empty ID, want an ID", other.Value)
	}
	if otherID == id {
		t.Errorf("the cookie %q has the ID %q of the first browser, want another ID", other.Value, otherID)
	}
}

// TestCookieAttributes checks the attributes of the cookie of a browser.
func TestCookieAttributes(t *testing.T) {
	for _, secure := range []bool{false, true} {
		b := NewBrowsers(testKey, secure)

		cookie := b.Cookie("", testHash)

		if cookie.Name != "known_browser" {
			t.Errorf("secure %v: the cookie has the name %q, want known_browser", secure, cookie.Name)
		}
		if cookie.Path != "/login" {
			t.Errorf("secure %v: the cookie has the path %q, want /login", secure, cookie.Path)
		}
		if cookie.MaxAge != 31536000 {
			t.Errorf("secure %v: the cookie has the max age %d, want 31536000", secure, cookie.MaxAge)
		}
		if !cookie.HttpOnly {
			t.Errorf("secure %v: the cookie is not HttpOnly, want it HttpOnly", secure)
		}
		if cookie.SameSite != http.SameSiteStrictMode {
			t.Errorf("secure %v: the cookie has the SameSite %v, want Strict", secure, cookie.SameSite)
		}
		if cookie.Secure != secure {
			t.Errorf("secure %v: the cookie has Secure = %v, want %v", secure, cookie.Secure, secure)
		}
	}
}

// TestUnknownCookies checks that the browsers do not recognize the cookies
// they did not sign, or the ones that are not theirs.
func TestUnknownCookies(t *testing.T) {
	b := NewBrowsers(testKey, false)

	cookie := b.Cookie("", testHash)
	parts := strings.Split(cookie.Value, ".")
	if len(parts) != 3 {
		t.Fatalf("the cookie %q has %d parts, want 3", cookie.Value, len(parts))
	}
	id, expires, signature := parts[0], parts[1], parts[2]

	// A later expiry, with the same signature.
	later := time.Now().Add(2 * Lifetime).Unix()

	// The last character of the signature, changed to another one.
	changed := signature[:len(signature)-1]
	if signature[len(signature)-1] == 'a' {
		changed += "b"
	} else {
		changed += "a"
	}

	tests := []struct {
		name  string
		value string
		key   []byte
		hash  []byte
	}{
		{
			name:  "empty",
			value: "",
			key:   testKey,
			hash:  testHash,
		},
		{
			name:  "one part",
			value: "x",
			key:   testKey,
			hash:  testHash,
		},
		{
			name:  "three parts of nonsense",
			value: "a.b.c",
			key:   testKey,
			hash:  testHash,
		},
		{
			name:  "another id",
			value: "another" + "." + expires + "." + signature,
			key:   testKey,
			hash:  testHash,
		},
		{
			name:  "a later expiry",
			value: id + "." + strconv.FormatInt(later, 10) + "." + signature,
			key:   testKey,
			hash:  testHash,
		},
		{
			name:  "another last character",
			value: id + "." + expires + "." + changed,
			key:   testKey,
			hash:  testHash,
		},
		{
			name:  "without the signature",
			value: id + "." + expires,
			key:   testKey,
			hash:  testHash,
		},
		{
			name:  "with an extra part",
			value: cookie.Value + ".x",
			key:   testKey,
			hash:  testHash,
		},
		{
			name:  "with another key",
			value: cookie.Value,
			key:   []byte("another key of the tests"),
			hash:  testHash,
		},
		{
			name:  "with another password hash",
			value: cookie.Value,
			key:   testKey,
			hash:  []byte("another hash of the password of the tests"),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			reader := NewBrowsers(test.key, false)

			got, ok := reader.ID(test.value, test.hash)
			if ok {
				t.Errorf("the value %q is recognized with the ID %q, want it refused", test.value, got)
			}
			if got != "" {
				t.Errorf("the value %q gives the ID %q, want the empty ID", test.value, got)
			}
		})
	}
}

// TestBrowserIsForgottenAfterAYear checks that the browser is recognized
// until its lifetime has passed, and not after it.
func TestBrowserIsForgottenAfterAYear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := NewBrowsers(testKey, false)

		cookie := b.Cookie("", testHash)

		id, ok := b.ID(cookie.Value, testHash)
		if !ok {
			t.Fatalf("the cookie %q is not recognized, want it recognized", cookie.Value)
		}

		time.Sleep(Lifetime - time.Second)

		got, ok := b.ID(cookie.Value, testHash)
		if !ok {
			t.Fatalf("the cookie %q one second before the lifetime is not recognized, want it recognized", cookie.Value)
		}
		if got != id {
			t.Errorf("the cookie %q has the ID %q, want %q", cookie.Value, got, id)
		}

		time.Sleep(time.Second)

		if got, ok := b.ID(cookie.Value, testHash); ok {
			t.Errorf("the cookie %q after the lifetime is recognized with the ID %q, want it refused", cookie.Value, got)
		}
	})
}
