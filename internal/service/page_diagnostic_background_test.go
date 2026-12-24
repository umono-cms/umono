package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/models"
)

// hookedPageThemes calls the hook with every page that renders.
type hookedPageThemes func(page models.SitePage)

func (hook hookedPageThemes) PageRender(page models.SitePage) (PageRender, error) {
	hook(page)
	return PageRender{}, nil
}

func (hook hookedPageThemes) CheckBinding(models.SitePage, *models.SitePage) error { return nil }

// failingContextProvider fails for a page that uses the key site/broken.
type failingContextProvider struct{}

func (failingContextProvider) BuildCompileContext(_ context.Context, keys []string) (map[string]any, error) {
	if slices.Contains(keys, "site/broken") {
		return nil, errors.New("the context is broken")
	}
	return map[string]any{}, nil
}

// waitFor fails the test when done is not closed in 10 seconds.
func waitFor(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: still waiting after 10 seconds", what)
	}
}

// inBackground runs fn and returns a channel that is closed at its end.
func inBackground(fn func()) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	return done
}

// TestRecomputeAllDiagnosticsContinuesAfterAFailedPage: a page whose render
// panics or fails is logged and keeps its diagnostics, the others go on.
func TestRecomputeAllDiagnosticsContinuesAfterAFailedPage(t *testing.T) {
	db, _ := newDiagnosticFileDB(t)
	svc := newDiagnosticServiceOn(t, db, failingContextProvider{})

	first := createStalePage(t, db, "first", "Hello")
	panics := createStalePage(t, db, "panics", "Hello")
	fails := createStalePage(t, db, "fails", "{{ context(site/broken) }}")
	last := createStalePage(t, db, "last", "{{ MISSING }}")

	svc.SetPageThemes(hookedPageThemes(func(page models.SitePage) {
		if page.ID == panics.ID {
			panic("a broken render")
		}
	}))

	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)

	svc.RecomputeAllDiagnostics(context.Background())

	for _, tc := range []struct {
		page models.SitePage
		want []string
	}{
		{first, []string{}},
		{panics, []string{"stale"}},
		{fails, []string{"stale"}},
		{last, []string{"unknown-component"}},
	} {
		if got := diagnosticCodes(t, db, tc.page.ID); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("the diagnostics of the page %s are %v, want %v", tc.page.Name, got, tc.want)
		}
	}

	for _, want := range []string{
		fmt.Sprintf("page %d: panic: a broken render", panics.ID),
		fmt.Sprintf("page %d: the context is broken", fails.ID),
	} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("the log does not hold %q\n%s", want, logs.String())
		}
	}
}

// TestSaveDoesNotWaitForTheDiagnosticsOfOtherPages: a page is saved and
// another one is created while the render of a third page hangs.
func TestSaveDoesNotWaitForTheDiagnosticsOfOtherPages(t *testing.T) {
	db, _ := newDiagnosticFileDB(t)
	svc := newDiagnosticServiceOn(t, db)

	slow := createStalePage(t, db, "slow", "Hello")
	saved := createStalePage(t, db, "saved", "Hello")

	entered, release := make(chan struct{}), make(chan struct{})
	svc.SetPageThemes(hookedPageThemes(func(page models.SitePage) {
		if page.ID == slow.ID {
			close(entered)
			<-release
		}
	}))

	all := inBackground(func() { svc.RecomputeAllDiagnostics(context.Background()) })
	waitFor(t, entered, "the render of the slow page")

	var created models.SitePage
	saves := inBackground(func() {
		saved.Content = "{{ MISSING }}"
		if _, errs := svc.Update(saved); len(errs) > 0 {
			t.Errorf("Update errors: %v", errs)
		}
		var errs []error
		created, errs = svc.Create(models.SitePage{Name: "New", Slug: "new", Enabled: true, Content: "{{ MISSING }}"})
		if len(errs) > 0 {
			t.Errorf("Create errors: %v", errs)
		}
	})
	waitFor(t, saves, "the saves during the recomputation")

	want := []string{"unknown-component"}
	for _, page := range []models.SitePage{saved, created} {
		if got := diagnosticCodes(t, db, page.ID); !reflect.DeepEqual(got, want) {
			t.Errorf("the diagnostics of the page %s are %v, want %v", page.Name, got, want)
		}
	}
	if got := diagnosticCodes(t, db, slow.ID); !reflect.DeepEqual(got, []string{"stale"}) {
		t.Errorf("the diagnostics of the slow page are %v during its render, want the old ones", got)
	}

	close(release)
	waitFor(t, all, "the recomputation")

	if got := diagnosticCodes(t, db, slow.ID); len(got) != 0 {
		t.Errorf("the diagnostics of the slow page are %v, want none", got)
	}
	if got := diagnosticCodes(t, db, saved.ID); !reflect.DeepEqual(got, want) {
		t.Errorf("the diagnostics of the saved page are %v at the end, want %v", got, want)
	}
}

// TestDeleteDuringTheRecomputationLeavesNoDiagnostics: a page is deleted
// while it renders: its diagnostics are not stored after it is gone.
func TestDeleteDuringTheRecomputationLeavesNoDiagnostics(t *testing.T) {
	db, _ := newDiagnosticFileDB(t)
	svc := newDiagnosticServiceOn(t, db)

	page := createStalePage(t, db, "page", "{{ MISSING }}")

	entered, release := make(chan struct{}), make(chan struct{})
	svc.SetPageThemes(hookedPageThemes(func(models.SitePage) {
		close(entered)
		<-release
	}))

	all := inBackground(func() { svc.RecomputeAllDiagnostics(context.Background()) })
	waitFor(t, entered, "the render of the page")

	deleted := inBackground(func() {
		if err := svc.Delete(page.ID); err != nil {
			t.Errorf("Delete: %v", err)
		}
	})
	// A Delete that does not wait for the render ends here.
	select {
	case <-deleted:
	case <-time.After(200 * time.Millisecond):
	}

	close(release)
	waitFor(t, all, "the recomputation")
	waitFor(t, deleted, "the delete")

	if got := diagnosticRows(t, db); len(got) != 0 {
		t.Errorf("the diagnostics are %+v, want none", got)
	}
}
