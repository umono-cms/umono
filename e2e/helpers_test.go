//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/mxschmitt/playwright-go"
)

// artifactsDir is where a failing test saves its trace and screenshot. It is
// empty unless E2E_ARTIFACTS is set.
var artifactsDir = os.Getenv("E2E_ARTIFACTS")

// sessions are the session cookies that login shares between the tests, by the
// URL of their instance.
var sessions = map[string]playwright.OptionalCookie{}

// adminPage is a page in its own browser context. It records the errors the
// page reports and fails the test at cleanup for each error that was not
// allowed with allowError.
type adminPage struct {
	playwright.Page
	t *testing.T
	// url is the URL of its instance.
	url     string
	mu      sync.Mutex
	errors  []string
	allowed []string
}

// htmxErrorScript reports the htmx error events as console errors.
const htmxErrorScript = `["htmx:targetError", "htmx:responseError"].forEach(function (name) {
  document.addEventListener(name, function () { console.error(name); });
})`

// newPageIn opens a page in a new browser context of the browser b for the
// instance at url.
func newPageIn(t *testing.T, b playwright.Browser, url string) *adminPage {
	t.Helper()
	ctx, err := b.NewContext(playwright.BrowserNewContextOptions{BaseURL: playwright.String(url)})
	if err != nil {
		t.Fatalf("new context: %v", err)
	}
	if err := ctx.AddInitScript(playwright.Script{Content: playwright.String(htmxErrorScript)}); err != nil {
		t.Fatalf("add init script: %v", err)
	}
	if artifactsDir != "" {
		if err := ctx.Tracing().Start(playwright.TracingStartOptions{Screenshots: playwright.Bool(true), Snapshots: playwright.Bool(true)}); err != nil {
			t.Fatalf("start tracing: %v", err)
		}
	}
	page, err := ctx.NewPage()
	if err != nil {
		t.Fatalf("new page: %v", err)
	}
	p := &adminPage{Page: page, t: t, url: url}
	page.OnConsole(func(msg playwright.ConsoleMessage) {
		if msg.Type() == "error" {
			p.record(fmt.Sprintf("console: %s (%s)", msg.Text(), msg.Location().URL))
		}
	})
	page.OnPageError(func(err error) {
		p.record("pageerror: " + err.Error())
	})
	page.OnResponse(func(res playwright.Response) {
		if res.Status() >= 500 {
			p.record(fmt.Sprintf("response: %d %s", res.Status(), res.URL()))
		}
	})
	t.Cleanup(func() {
		p.mu.Lock()
		errs := append([]string(nil), p.errors...)
		allowed := append([]string(nil), p.allowed...)
		p.mu.Unlock()
		for _, e := range errs {
			ok := false
			for _, a := range allowed {
				if strings.Contains(e, a) {
					ok = true
					break
				}
			}
			if !ok {
				t.Errorf("page error: %s", e)
			}
		}
		if artifactsDir != "" {
			p.saveArtifacts(ctx)
		}
		_ = ctx.Close()
	})
	return p
}

// newPageAt opens a page in a new browser context of the instance at url.
func newPageAt(t *testing.T, url string) *adminPage {
	t.Helper()
	return newPageIn(t, browser, url)
}

// newPage opens a page of the instance at baseURL.
func newPage(t *testing.T) *adminPage {
	t.Helper()
	return newPageAt(t, baseURL)
}

// newDevPage opens a page of the instance in theme dev mode.
func newDevPage(t *testing.T) *adminPage {
	t.Helper()
	return newPageAt(t, devBaseURL)
}

func (p *adminPage) record(e string) {
	p.mu.Lock()
	p.errors = append(p.errors, e)
	p.mu.Unlock()
}

// allowError lets the test expect the errors that contain substr.
func (p *adminPage) allowError(substr string) {
	p.mu.Lock()
	p.allowed = append(p.allowed, substr)
	p.mu.Unlock()
}

// saveArtifacts saves the trace and a screenshot of a failing test to
// artifactsDir. The trace of a passing test is dropped.
func (p *adminPage) saveArtifacts(ctx playwright.BrowserContext) {
	if !p.t.Failed() {
		_ = ctx.Tracing().Stop()
		return
	}
	name := strings.ReplaceAll(p.t.Name(), "/", "_")
	if err := os.MkdirAll(artifactsDir, 0o755); err != nil {
		p.t.Logf("save artifacts: %v", err)
		return
	}
	if _, err := p.Screenshot(playwright.PageScreenshotOptions{Path: playwright.String(filepath.Join(artifactsDir, name+".png")), FullPage: playwright.Bool(true)}); err != nil {
		p.t.Logf("save screenshot: %v", err)
	}
	if err := ctx.Tracing().Stop(filepath.Join(artifactsDir, name+"-trace.zip")); err != nil {
		p.t.Logf("save trace: %v", err)
	}
}

// fillLogin goes to /admin/login and fills the form with the username and the
// password.
func (p *adminPage) fillLogin(password string) {
	p.t.Helper()
	if _, err := p.Goto("/admin/login"); err != nil {
		p.t.Fatalf("goto /admin/login: %v", err)
	}
	if err := p.Locator("#username").Fill(testUsername); err != nil {
		p.t.Fatalf("fill username: %v", err)
	}
	if err := p.Locator("#password").Fill(password); err != nil {
		p.t.Fatalf("fill password: %v", err)
	}
}

// signIn signs in with the form of /admin/login and waits for the admin panel.
func (p *adminPage) signIn() {
	p.t.Helper()
	p.fillLogin(testPassword)
	if err := p.Locator("#submitBtn").Click(); err != nil {
		p.t.Fatalf("click submit: %v", err)
	}
	if err := p.Locator("#logout-button").WaitFor(); err != nil {
		p.t.Fatalf("wait for the admin panel: %v", err)
	}
}

// login opens the admin panel with the session that the tests share. The
// first call at an instance signs in with the form. The others take over its
// session, because Umono limits the attempts to sign in.
func (p *adminPage) login() {
	p.t.Helper()
	if cookie, ok := sessions[p.url]; ok {
		if err := p.Context().AddCookies([]playwright.OptionalCookie{cookie}); err != nil {
			p.t.Fatalf("add the session cookie: %v", err)
		}
		if _, err := p.Goto("/admin"); err != nil {
			p.t.Fatalf("goto /admin: %v", err)
		}
		if err := p.Locator("#logout-button").WaitFor(); err != nil {
			p.t.Fatalf("wait for the admin panel: %v", err)
		}
		return
	}

	p.signIn()

	cookies, err := p.Context().Cookies(p.url + "/admin")
	if err != nil {
		p.t.Fatalf("read the cookies: %v", err)
	}
	for _, c := range cookies {
		if c.Name == "session_id" {
			sessions[p.url] = c.ToOptionalCookie()
			return
		}
	}
	p.t.Fatal("the session cookie is missing")
}

// acceptDialogs accepts the confirm dialogs of hx-confirm.
func (p *adminPage) acceptDialogs() {
	p.OnDialog(func(d playwright.Dialog) { _ = d.Accept() })
}

// createPage creates a page in the page editor and returns the URL of its
// editor.
func (p *adminPage) createPage(name, slug, content string, enabled bool) string {
	p.t.Helper()
	if _, err := p.Goto("/admin/site-pages/new"); err != nil {
		p.t.Fatalf("goto /admin/site-pages/new: %v", err)
	}
	if err := p.Locator("#name").Fill(name); err != nil {
		p.t.Fatalf("fill name: %v", err)
	}
	if err := p.Locator("#slug").Fill(slug); err != nil {
		p.t.Fatalf("fill slug: %v", err)
	}
	if err := p.Locator("#content").Fill(content); err != nil {
		p.t.Fatalf("fill content: %v", err)
	}
	if enabled {
		if err := p.Locator("#enabled-checkbox").SetChecked(true, playwright.LocatorSetCheckedOptions{Force: playwright.Bool(true)}); err != nil {
			p.t.Fatalf("set enabled: %v", err)
		}
	}
	if err := p.Locator("#editor-submit-button").Click(); err != nil {
		p.t.Fatalf("click submit: %v", err)
	}
	if err := p.WaitForURL(regexp.MustCompile(`/admin/site-pages/\d+$`)); err != nil {
		p.t.Fatalf("wait for new page url: %v", err)
	}
	return p.URL()
}
