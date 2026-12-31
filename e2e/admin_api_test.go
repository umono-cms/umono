//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// openSettings opens the screen of the settings with the given slug and
// waits for its content.
func (p *adminPage) openSettings(slug string) {
	p.t.Helper()
	if err := p.Locator(`li a[hx-get="/admin/settings/` + slug + `"]`).Click(); err != nil {
		p.t.Fatalf("click the settings %s: %v", slug, err)
	}
	if err := p.Locator("#settings-" + slug + "-content").WaitFor(); err != nil {
		p.t.Fatalf("wait for the settings %s: %v", slug, err)
	}
}

// createAPIToken creates a token of the Admin API with the given name and
// returns its value. The value is shown only once, so the test must not
// print it when it fails.
func (p *adminPage) createAPIToken(name string) string {
	p.t.Helper()
	if err := p.Locator("#admin-api-token-name").Fill(name); err != nil {
		p.t.Fatalf("fill the name of the token: %v", err)
	}
	if err := p.Locator("#admin-api-token-create-button").Click(); err != nil {
		p.t.Fatalf("click the create button of the token: %v", err)
	}
	if err := p.Locator("#admin-api-new-token").WaitFor(); err != nil {
		p.t.Fatalf("wait for the new token: %v", err)
	}
	token, err := p.Locator("#admin-api-new-token").TextContent()
	if err != nil {
		p.t.Fatalf("read the new token: %v", err)
	}
	if token == "" {
		p.t.Fatal("the new token is empty")
	}
	return token
}

// sessionStorageText returns the content of the session storage of the page
// as a JSON text.
func (p *adminPage) sessionStorageText() string {
	p.t.Helper()
	value, err := p.Evaluate(`() => JSON.stringify(sessionStorage)`)
	if err != nil {
		p.t.Fatalf("read the session storage: %v", err)
	}
	text, ok := value.(string)
	if !ok {
		p.t.Fatalf("the session storage is not a text: %v", value)
	}
	return text
}

// TestCreatedTokenIsNotInTheCopyOfTheScreen expects that a token of the Admin
// API, which is shown only once, is not in the copy of the screen that htmx
// keeps in the session storage for the back button. The rest of the screen
// must be in the copy.
func TestCreatedTokenIsNotInTheCopyOfTheScreen(t *testing.T) {
	tests := []struct {
		name string
		// visitBefore tells whether the screen of the tokens is opened before
		// the token is created.
		visitBefore bool
	}{
		{name: "first visit"},
		{name: "visited before", visitBefore: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newPage(t)
			p.login()
			if _, err := p.Goto("/admin/settings/admin-api"); err != nil {
				t.Fatalf("goto /admin/settings/admin-api: %v", err)
			}
			if tt.visitBefore {
				p.openSettings("updates")
				p.openSettings("admin-api")
			}

			// The tests of a run share an instance, so a repeated run must not find the token of the one before.
			name := fmt.Sprintf("E2E Token %s %d", tt.name, time.Now().UnixNano())
			token := p.createAPIToken(name)
			p.openSettings("updates")

			stored := p.sessionStorageText()
			if strings.Contains(stored, token) {
				t.Fatal("the session storage has the token")
			}
			if !strings.Contains(stored, name) {
				t.Fatal("the session storage has no copy of the screen")
			}

			if _, err := p.GoBack(); err != nil {
				t.Fatalf("go back: %v", err)
			}
			if err := p.Locator("#settings-admin-api-content").WaitFor(); err != nil {
				t.Fatalf("wait for the settings admin-api: %v", err)
			}
			if err := expect.Locator(p.Locator("#admin-api-new-token")).ToHaveCount(0); err != nil {
				t.Fatalf("assert that the token is not shown: %v", err)
			}
			html, err := p.Content()
			if err != nil {
				t.Fatalf("read the content: %v", err)
			}
			if strings.Contains(html, token) {
				t.Fatal("the page has the token")
			}
			if err := expect.Locator(p.Locator(`#settings-admin-api-content p:text-is("` + name + `")`)).ToBeVisible(); err != nil {
				t.Fatalf("assert that the name of the token is shown: %v", err)
			}

			stored = p.sessionStorageText()
			if strings.Contains(stored, token) {
				t.Fatal("the session storage has the token after going back")
			}
		})
	}
}
