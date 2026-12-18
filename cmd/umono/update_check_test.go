package main

import (
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/credentials"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/sqlite"
	"github.com/umono-cms/umono/internal/theme"
	"gorm.io/gorm"
)

// lastUserAgent holds the User-Agent header of the last request of the test
// server. It is set before the tests read it.
var lastUserAgent atomic.Value

// newUpdateCheckApp builds the app in a temporary working directory with an
// empty database, the admin credentials of the tests and a server that
// answers the update checks with the release v0.11.3. It returns the app,
// the number of requests the server got and the buffer the log writes to.
func newUpdateCheckApp(t *testing.T, version, devRoot string) (*umonoApp, *atomic.Int64, *syncBuffer) {
	t.Helper()

	t.Chdir(t.TempDir())

	for _, kv := range []struct{ key, value string }{
		{credentials.HashedUsernameEnvKey, testAdminUsername},
		{credentials.HashedPasswordEnvKey, testAdminPassword},
	} {
		h, err := credentials.Hash(kv.value)
		if err != nil {
			t.Fatalf("hash %s: %v", kv.key, err)
		}
		t.Setenv(kv.key, credentials.Encode(h))
	}

	t.Setenv("SESSION_DRIVER", "")

	db, err := gorm.Open(sqlite.Open("umono.db"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	secret := newTestSecret(t)

	oldVersion := umono.Version
	umono.Version = version
	t.Cleanup(func() {
		umono.Version = oldVersion
	})

	requests := &atomic.Int64{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		lastUserAgent.Store(r.Header.Get("User-Agent"))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"tag_name":"v0.11.3"}`))
	}))
	t.Cleanup(srv.Close)

	oldURL := latestReleaseURL
	latestReleaseURL = srv.URL
	t.Cleanup(func() {
		latestReleaseURL = oldURL
	})

	buffer := &syncBuffer{}
	log.SetOutput(buffer)
	t.Cleanup(func() {
		log.SetOutput(os.Stderr)
	})

	app, err := newApp(db, secret, devRoot, theme.RegistryURL)
	if err != nil {
		t.Fatalf("new app: %v", err)
	}

	return app, requests, buffer
}

// TestUpdateChecksOfADevelopmentBuild: a development build never checks for
// updates.
func TestUpdateChecksOfADevelopmentBuild(t *testing.T) {
	app, requests, buffer := newUpdateCheckApp(t, "dev", "")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	app.updateChecks.Start(ctx)

	time.Sleep(300 * time.Millisecond)

	if got := requests.Load(); got != 0 {
		t.Fatalf("the server got %d requests, want none", got)
	}

	if !strings.Contains(buffer.String(), service.DevelopmentBuildUpdateLog) {
		t.Fatalf("the log %q does not contain %q", buffer.String(), service.DevelopmentBuildUpdateLog)
	}

	cancel()
	time.Sleep(50 * time.Millisecond)
}

// TestUpdateChecksInTheThemeDevMode: the theme dev mode never checks for
// updates.
func TestUpdateChecksInTheThemeDevMode(t *testing.T) {
	app, requests, buffer := newUpdateCheckApp(t, "0.11.2", t.TempDir())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	app.updateChecks.Start(ctx)

	time.Sleep(300 * time.Millisecond)

	if got := requests.Load(); got != 0 {
		t.Fatalf("the server got %d requests, want none", got)
	}

	if !strings.Contains(buffer.String(), service.ThemeDevModeUpdateLog) {
		t.Fatalf("the log %q does not contain %q", buffer.String(), service.ThemeDevModeUpdateLog)
	}

	cancel()
	time.Sleep(50 * time.Millisecond)
}

// TestUpdateChecksOfARelease: a release asks for the latest release.
func TestUpdateChecksOfARelease(t *testing.T) {
	app, requests, buffer := newUpdateCheckApp(t, "0.11.2", "")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	app.updateChecks.Start(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for requests.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	if got := requests.Load(); got != 1 {
		t.Fatalf("the server got %d requests, want one", got)
	}

	if got, _ := lastUserAgent.Load().(string); got != "Umono" {
		t.Fatalf("the User-Agent of the last request is %q, want %q", got, "Umono")
	}

	deadline = time.Now().Add(2 * time.Second)
	for {
		state := app.updateChecks.State()
		if state.LastCheck != nil {
			if !state.LastCheck.OK {
				t.Fatalf("the last check is %+v, want a successful one", state.LastCheck)
			}
			break
		}

		if !time.Now().Before(deadline) {
			t.Fatal("the state of the update checks has no round yet")
		}

		time.Sleep(10 * time.Millisecond)
	}

	if got, want := app.updateChecks.State().Target, "0.11.3"; got != want {
		t.Fatalf("Target = %q, want %q", got, want)
	}

	if strings.Contains(buffer.String(), service.DevelopmentBuildUpdateLog) ||
		strings.Contains(buffer.String(), service.ThemeDevModeUpdateLog) {
		t.Fatalf("the log %q contains a line of a build that does not check", buffer.String())
	}

	cancel()
	time.Sleep(50 * time.Millisecond)
}

// TestNewAppDoesNotCheckForUpdates: newApp does not start the update checks.
func TestNewAppDoesNotCheckForUpdates(t *testing.T) {
	_, requests, _ := newUpdateCheckApp(t, "0.11.2", "")

	time.Sleep(300 * time.Millisecond)

	if got := requests.Load(); got != 0 {
		t.Fatalf("the server got %d requests, want none", got)
	}
}
