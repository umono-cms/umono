package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/umono-cms/umono/internal/credentials"
	"github.com/umono-cms/umono/internal/i18n"
	"github.com/umono-cms/umono/internal/login"
	"github.com/umono-cms/umono/internal/session"
)

// limitKey is the key the browsers of the login are signed with.
const limitKey = "key"

// setLimitEnv sets the hashes of the credentials of the tests.
func setLimitEnv(t *testing.T) {
	t.Helper()

	t.Setenv("HASHED_USERNAME", validHash(t, "admin"))
	t.Setenv("HASHED_PASSWORD", validHash(t, "secret"))
}

// limitedLogin is a login that counts in checks how often it checks a
// credential, twice for each attempt.
type limitedLogin struct {
	auth   *authHandler
	checks atomic.Int64
}

// newLimitedLogin returns a login that counts its checks.
func newLimitedLogin() *limitedLogin {
	l := &limitedLogin{
		auth: NewAuthHandler(session.NewMemoryStore(false), login.NewBrowsers([]byte(limitKey), false)),
	}

	l.auth.matches = func(hashed []byte, value string) bool {
		l.checks.Add(1)
		return credentials.Matches(hashed, value)
	}

	return l
}

// post sends the password to the login and returns its answer.
func (l *limitedLogin) post(password string, cookies ...*http.Cookie) *http.Response {
	form := url.Values{"username": {"admin"}, "password": {password}}

	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}

	return serveHandler(Func(l.auth.Login), req)
}

// signedIn reports whether res signs the browser in.
func signedIn(res *http.Response) bool {
	return res.StatusCode == http.StatusOK && res.Header.Get("HX-Redirect") == "/admin"
}

// bodyOf returns the body of res.
func bodyOf(t *testing.T, res *http.Response) string {
	t.Helper()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()

	return string(body)
}

// TestLoginRefusesTheEleventhAttempt checks that the login lets ten
// attempts through and refuses the following ones until an attempt comes
// back.
func TestLoginRefusesTheEleventhAttempt(t *testing.T) {
	setLimitEnv(t)

	synctest.Test(t, func(t *testing.T) {
		l := newLimitedLogin()

		for i := range 10 {
			res := l.post("wrong")
			if res.StatusCode != http.StatusOK {
				t.Fatalf("attempt %d: status = %d, want 200", i+1, res.StatusCode)
			}
			if body := bodyOf(t, res); !strings.Contains(body, "auth.invalid_credentials") {
				t.Fatalf("attempt %d: body = %q, want it to hold auth.invalid_credentials", i+1, body)
			}
		}

		res := l.post("wrong")
		if res.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("attempt 11: status = %d, want 429", res.StatusCode)
		}
		if got := res.Header.Get("Retry-After"); got != "6" {
			t.Errorf("attempt 11: Retry-After = %q, want %q", got, "6")
		}
		if body := bodyOf(t, res); !strings.Contains(body, "auth.too_many_attempts") {
			t.Fatalf("attempt 11: body = %q, want it to hold auth.too_many_attempts", body)
		}

		time.Sleep(1500 * time.Millisecond)

		res = l.post("wrong")
		if res.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("attempt after 1.5s: status = %d, want 429", res.StatusCode)
		}
		if got := res.Header.Get("Retry-After"); got != "5" {
			t.Errorf("attempt after 1.5s: Retry-After = %q, want %q", got, "5")
		}
		bodyOf(t, res)

		time.Sleep(4500 * time.Millisecond)

		res = l.post("secret")
		if !signedIn(res) {
			t.Fatalf("attempt after 6s: status = %d, redirect = %q, want it to sign in",
				res.StatusCode, res.Header.Get("HX-Redirect"))
		}
		bodyOf(t, res)

		res = l.post("secret")
		if res.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("attempt after 6s: status = %d, want 429", res.StatusCode)
		}
		bodyOf(t, res)
	})
}

// TestLoginOverTheLimitDoesNotCheckTheRightPassword checks that the login
// over the limit does not check the password of the browser.
func TestLoginOverTheLimitDoesNotCheckTheRightPassword(t *testing.T) {
	setLimitEnv(t)

	synctest.Test(t, func(t *testing.T) {
		l := newLimitedLogin()

		for range 10 {
			res := l.post("wrong")
			if res.StatusCode != http.StatusOK {
				t.Fatalf("attempt: status = %d, want 200", res.StatusCode)
			}
			bodyOf(t, res)
		}

		res := l.post("secret")
		if res.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("attempt over the limit: status = %d, want 429", res.StatusCode)
		}
		if got := res.Header.Get("HX-Redirect"); got != "" {
			t.Errorf("attempt over the limit: HX-Redirect = %q, want it to be empty", got)
		}
		for _, cookie := range res.Cookies() {
			if cookie.Name == session.CookieName && cookie.Value != "" {
				t.Errorf("attempt over the limit: cookie %q, want no session", cookie.String())
			}
		}
		if got := l.checks.Load(); got != 20 {
			t.Errorf("checks = %d, want 20", got)
		}
		bodyOf(t, res)

		time.Sleep(6 * time.Second)

		res = l.post("secret")
		if !signedIn(res) {
			t.Fatalf("attempt after 6s: status = %d, redirect = %q, want it to sign in",
				res.StatusCode, res.Header.Get("HX-Redirect"))
		}
		bodyOf(t, res)
	})
}

// TestLoginChecksTenOfFiftyAttemptsAtOnce checks that only ten of fifty
// attempts that come at the same time are checked, because the attempt is
// counted before the check.
func TestLoginChecksTenOfFiftyAttemptsAtOnce(t *testing.T) {
	setLimitEnv(t)

	synctest.Test(t, func(t *testing.T) {
		l := newLimitedLogin()

		l.auth.matches = func(hashed []byte, value string) bool {
			l.checks.Add(1)
			time.Sleep(time.Second)
			return false
		}

		responses := make([]*http.Response, 50)

		var wg sync.WaitGroup
		for i := range 50 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				responses[i] = l.post("wrong")
			}()
		}
		wg.Wait()

		var ok, refused int
		for _, res := range responses {
			if res == nil {
				t.Fatal("an attempt has no answer")
			}
			switch res.StatusCode {
			case http.StatusOK:
				ok++
			case http.StatusTooManyRequests:
				refused++
			default:
				t.Errorf("attempt: status = %d, want 200 or 429", res.StatusCode)
			}
			bodyOf(t, res)
		}

		if ok != 10 {
			t.Errorf("attempts with status 200 = %d, want 10", ok)
		}
		if refused != 40 {
			t.Errorf("attempts with status 429 = %d, want 40", refused)
		}
		if got := l.checks.Load(); got != 20 {
			t.Errorf("checks = %d, want 20", got)
		}
	})
}

// TestLoginCountsEachRecognizedBrowserApart checks that the login counts
// the attempts of every recognized browser apart, so an attack on the login
// does not keep the owner of the site out.
func TestLoginCountsEachRecognizedBrowserApart(t *testing.T) {
	setLimitEnv(t)

	synctest.Test(t, func(t *testing.T) {
		l := newLimitedLogin()

		res := l.post("secret")
		if !signedIn(res) {
			t.Fatalf("first sign-in: status = %d, redirect = %q, want it to sign in",
				res.StatusCode, res.Header.Get("HX-Redirect"))
		}
		bodyOf(t, res)
		a := findCookie(t, res.Cookies(), login.CookieName)

		res = l.post("secret")
		if !signedIn(res) {
			t.Fatalf("second sign-in: status = %d, redirect = %q, want it to sign in",
				res.StatusCode, res.Header.Get("HX-Redirect"))
		}
		bodyOf(t, res)
		b := findCookie(t, res.Cookies(), login.CookieName)

		for i := range 10 {
			res = l.post("wrong", a)
			if res.StatusCode != http.StatusOK {
				t.Fatalf("attempt %d of the browser a: status = %d, want 200", i+1, res.StatusCode)
			}
			bodyOf(t, res)
		}

		res = l.post("secret", a)
		if res.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("attempt over the limit of the browser a: status = %d, want 429", res.StatusCode)
		}
		bodyOf(t, res)

		res = l.post("wrong")
		if res.StatusCode != http.StatusOK {
			t.Fatalf("attempt of an unknown browser: status = %d, want 200", res.StatusCode)
		}
		bodyOf(t, res)

		refused := false
		for range 10 {
			res = l.post("wrong")
			if res.StatusCode == http.StatusTooManyRequests {
				refused = true
				break
			}
			if res.StatusCode != http.StatusOK {
				t.Fatalf("attempt of an unknown browser: status = %d, want 200 or 429", res.StatusCode)
			}
			bodyOf(t, res)
		}
		if !refused {
			t.Fatal("the unknown browser has not been refused after 10 attempts, want it refused")
		}
		bodyOf(t, res)

		res = l.post("secret")
		if res.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("sign-in of an unknown browser: status = %d, want 429", res.StatusCode)
		}
		bodyOf(t, res)

		res = l.post("secret", b)
		if !signedIn(res) {
			t.Fatalf("sign-in of the browser b: status = %d, redirect = %q, want it to sign in",
				res.StatusCode, res.Header.Get("HX-Redirect"))
		}
		bodyOf(t, res)
	})
}

// TestLocalesHaveTheLoginLimitMessage checks that every locale has its own
// text of the message of the login limit.
func TestLocalesHaveTheLoginLimitMessage(t *testing.T) {
	bundle := loadThemesTestBundle(t)

	english := bundle.Translator("en").T("auth.too_many_attempts")

	for _, locale := range bundle.SupportedLocales() {
		translation := bundle.Translator(locale.Code).T("auth.too_many_attempts")
		if translation == "" {
			t.Errorf("locale %q translation %q = %q, want not empty", locale.Code, "auth.too_many_attempts", translation)
		}
		if strings.HasPrefix(translation, i18n.MissingPrefix) {
			t.Errorf("locale %q translation %q = %q, want not to start with %q", locale.Code, "auth.too_many_attempts", translation, i18n.MissingPrefix)
		}
		if locale.Code != "en" && translation == english {
			t.Errorf("locale %q translation %q = %q, want it to differ from the English one", locale.Code, "auth.too_many_attempts", translation)
		}
	}
}
