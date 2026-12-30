//go:build e2e

package e2e

import (
	"strconv"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"
)

var expect = playwright.NewPlaywrightAssertions()

func TestLoginRejectsWrongPassword(t *testing.T) {
	p := newPage(t)
	if _, err := p.Goto("/admin/login"); err != nil {
		t.Fatalf("goto /admin/login: %v", err)
	}
	if err := p.Locator("#username").Fill(testUsername); err != nil {
		t.Fatalf("fill username: %v", err)
	}
	if err := p.Locator("#password").Fill("wrong-password"); err != nil {
		t.Fatalf("fill password: %v", err)
	}
	if err := p.Locator("#submitBtn").Click(); err != nil {
		t.Fatalf("click submit: %v", err)
	}
	if err := expect.Locator(p.Locator("#login-result")).ToContainText("Invalid username or password."); err != nil {
		t.Fatalf("assert login result: %v", err)
	}
	if err := expect.Page(p).ToHaveURL(baseURL + "/admin/login"); err != nil {
		t.Fatalf("assert url: %v", err)
	}
}

func TestLoginAndLogout(t *testing.T) {
	p := newPage(t)
	// The logout ends the session, so this test cannot use the session that
	// login shares between the tests.
	p.signIn()
	if err := expect.Locator(p.Locator("#logout-button")).ToBeVisible(); err != nil {
		t.Fatalf("assert logout button visible: %v", err)
	}
	if err := p.Locator("#logout-button").Click(); err != nil {
		t.Fatalf("click logout: %v", err)
	}
	if err := p.WaitForURL(baseURL + "/admin/login"); err != nil {
		t.Fatalf("wait for /admin/login: %v", err)
	}
	if _, err := p.Goto("/admin"); err != nil {
		t.Fatalf("goto /admin: %v", err)
	}
	if err := expect.Page(p).ToHaveURL(baseURL + "/admin/login"); err != nil {
		t.Fatalf("assert url: %v", err)
	}
}

// submitLogin clicks the submit button of the login form and returns the
// response of the login.
func (p *adminPage) submitLogin() playwright.Response {
	p.t.Helper()
	res, err := p.ExpectResponse(p.url+"/login", func() error {
		if err := p.Locator("#submitBtn").Click(); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		p.t.Fatalf("submit login: %v", err)
	}
	return res
}

// TestLoginLimit empties the counter that the unknown browsers share: a new
// browser is refused, and a browser that has signed in before still signs in.
// It has an instance of its own, so the other tests keep their attempts.
func TestLoginLimit(t *testing.T) {
	url, _, stop, err := startUmono(binPath, t.TempDir(), "limit", nil, nil)
	if err != nil {
		t.Fatalf("start umono: %v", err)
	}
	t.Cleanup(stop)

	owner := newPageAt(t, url)
	owner.signIn()
	if err := owner.Locator("#logout-button").Click(); err != nil {
		t.Fatalf("click logout: %v", err)
	}
	if err := owner.WaitForURL(url + "/admin/login"); err != nil {
		t.Fatalf("wait for /admin/login: %v", err)
	}
	owner.fillLogin(testPassword)

	newcomer := newPageAt(t, url)
	newcomer.allowError("status of 429")
	newcomer.fillLogin(testPassword)

	attacker := newPageAt(t, url)
	attacker.allowError("status of 429")
	attacker.fillLogin("wrong-password")

	// The attacker submits until the response has the status 429 and a
	// Retry-After of at least 5 seconds, so the counter stays empty for the
	// steps that follow.
	deadline := time.Now().Add(40 * time.Second)
	for {
		res := attacker.submitLogin()
		if res.Status() == 429 {
			retryAfter, err := res.HeaderValue("Retry-After")
			if err != nil {
				t.Fatalf("read the Retry-After header: %v", err)
			}
			seconds, err := strconv.Atoi(retryAfter)
			if err != nil {
				t.Fatalf("parse the Retry-After header: %v", err)
			}
			if seconds >= 5 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the attacker did not empty the counter")
		}
	}

	res := newcomer.submitLogin()
	if res.Status() != 429 {
		t.Fatalf("assert the status of the login: %d, want 429", res.Status())
	}
	if err := expect.Locator(newcomer.Locator("#login-result")).ToContainText("Too many sign-in attempts."); err != nil {
		t.Fatalf("assert login result: %v", err)
	}
	if err := expect.Locator(newcomer.Locator("#login-result")).ToContainText("use a browser you have signed in with before."); err != nil {
		t.Fatalf("assert login result: %v", err)
	}
	if err := expect.Locator(newcomer.Locator("#username")).ToHaveValue(testUsername); err != nil {
		t.Fatalf("assert username: %v", err)
	}
	if err := expect.Locator(newcomer.Locator("#password")).ToHaveValue(testPassword); err != nil {
		t.Fatalf("assert password: %v", err)
	}
	if err := expect.Page(newcomer).ToHaveURL(url + "/admin/login"); err != nil {
		t.Fatalf("assert url: %v", err)
	}

	res = owner.submitLogin()
	if res.Status() != 200 {
		t.Fatalf("assert the status of the login: %d, want 200", res.Status())
	}
	if err := expect.Locator(owner.Locator("#logout-button")).ToBeVisible(); err != nil {
		t.Fatalf("assert logout button visible: %v", err)
	}
}
