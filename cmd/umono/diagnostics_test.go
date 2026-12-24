package main

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/service"
)

// hookedThemes calls the hook with every page that renders.
type hookedThemes func(page models.SitePage)

func (hook hookedThemes) PageRender(page models.SitePage) (service.PageRender, error) {
	hook(page)
	return service.PageRender{}, nil
}

func (hook hookedThemes) CheckBinding(models.SitePage, *models.SitePage) error { return nil }

// TestStartRecomputesTheDiagnostics: a site that starts with a stale list of
// errors answers requests before the list is recomputed, and shows the right
// list at the end. A page whose render panics does not stop the site.
func TestStartRecomputesTheDiagnostics(t *testing.T) {
	app, db := newTestApp(t)
	cookie := loginCookie(t, app)

	slow := models.SitePage{Name: "Slow", Slug: "slow", Enabled: true, Content: "Hello"}
	panics := models.SitePage{Name: "Panics", Slug: "panics", Enabled: true, Content: "Hello"}
	broken := models.SitePage{Name: "Broken", Slug: "broken", Enabled: true, Content: "Text {{ MISSING }}"}
	for _, page := range []*models.SitePage{&slow, &panics, &broken} {
		if err := db.Create(page).Error; err != nil {
			t.Fatalf("create the page %s: %v", page.Name, err)
		}
	}
	if err := db.Create(&models.PageDiagnostic{PageID: slow.ID, Code: "stale-code"}).Error; err != nil {
		t.Fatalf("create the stale diagnostic: %v", err)
	}

	var confirmed atomic.Bool
	entered, release := make(chan struct{}), make(chan struct{})
	app.sitePages.SetPageThemes(hookedThemes(func(page models.SitePage) {
		if !confirmed.Load() {
			t.Error("a page rendered before the update was confirmed")
		}
		switch page.ID {
		case slow.ID:
			close(entered)
			<-release
		case panics.ID:
			panic("a broken render")
		}
	}))

	ln := localListener(t)
	srv := newServer(ln.Addr().String(), app)
	defer srv.Close()

	done := make(chan error, 1)
	go func() {
		done <- serveUntilRestart(srv, ln, app, db, nil, func() error {
			time.Sleep(50 * time.Millisecond)
			confirmed.Store(true)
			return nil
		})
	}()

	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("serveUntilRestart returned %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the diagnostics are not recomputed")
	}

	visit := func() {
		t.Helper()

		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Get("http://" + ln.Addr().String() + "/broken")
		if err != nil {
			t.Fatalf("get a page: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("the status is %d, want %d", resp.StatusCode, http.StatusOK)
		}
	}

	// The slow page still renders.
	visit()
	if _, body := get(t, app, "/admin/system/errors", cookie, false); !strings.Contains(body, "stale-code") {
		t.Error("the list lost its old state before the end of the recomputation")
	}

	close(release)

	deadline := time.Now().Add(10 * time.Second)
	for {
		_, body := get(t, app, "/admin/system/errors", cookie, false)
		if !strings.Contains(body, "stale-code") && strings.Contains(body, "unknown-component") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the list is still stale\n%s", body)
		}
		time.Sleep(20 * time.Millisecond)
	}

	visit()
}
