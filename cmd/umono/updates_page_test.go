package main

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/repository"
	"github.com/umono-cms/umono/internal/service"
)

// getUpdatesPage returns the Updates page of app as the admin sees it. It
// fails the test unless the status is 200.
func getUpdatesPage(t *testing.T, app http.Handler) string {
	t.Helper()

	cookie := loginCookie(t, app)

	status, body := get(t, app, "/admin/settings/updates", cookie, false)
	if status != http.StatusOK {
		t.Fatalf("got status %d, want %d", status, http.StatusOK)
	}

	return body
}

// TestUpdatesPageLastCheck checks that the Updates page tells the admin the
// kind of the failure of the last round of the update checks.
func TestUpdatesPageLastCheck(t *testing.T) {
	at := time.Date(2026, time.November, 28, 9, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name   string
		round  service.UpdateCheckRound
		want   []string
		absent []string
	}{
		{
			name:  "ok",
			round: service.UpdateCheckRound{At: at, Host: "api.github.com", OK: true},
			want:  []string{"api.github.com"},
			absent: []string{
				`id="updates-last-check-error"`,
			},
		},
		{
			name:  "unreachable",
			round: service.UpdateCheckRound{At: at, Host: "api.github.com", OK: false, Error: service.UpdateCheckUnreachable, Message: "ask https://api.github.com/x: dial tcp: timeout"},
			want: []string{
				`id="updates-last-check-error"`,
				"No answer came from GitHub.",
				"dial tcp: timeout",
			},
			absent: []string{
				"Status code:",
			},
		},
		{
			name:  "http_error",
			round: service.UpdateCheckRound{At: at, Host: "api.github.com", OK: false, Error: service.UpdateCheckHTTPError, Status: 403, Message: "https://api.github.com/x answered 403"},
			want: []string{
				`id="updates-last-check-error"`,
				"GitHub answered with an error.",
				"Status code:",
				"<code>403</code>",
			},
		},
		{
			name:  "too_large",
			round: service.UpdateCheckRound{At: at, Host: "api.github.com", OK: false, Error: service.UpdateCheckTooLarge, Message: "checksums.txt is larger than its limit of 1 MiB"},
			want: []string{
				`id="updates-last-check-error"`,
				"larger than its limit. Look at the release",
				"checksums.txt is larger than its limit of 1 MiB",
			},
			absent: []string{
				"Status code:",
			},
		},
		{
			name:  "invalid_response",
			round: service.UpdateCheckRound{At: at, Host: "api.github.com", OK: false, Error: service.UpdateCheckInvalidResponse, Message: "the tag v-x is not a version"},
			want: []string{
				`id="updates-last-check-error"`,
				"the release could not be used",
				"the tag v-x is not a version",
			},
			absent: []string{
				"Status code:",
			},
		},
		{
			name:  "checksum_mismatch",
			round: service.UpdateCheckRound{At: at, Host: "api.github.com", OK: false, Error: service.UpdateCheckChecksumMismatch, Message: "umono.tar.gz does not match checksums.txt"},
			want: []string{
				`id="updates-last-check-error"`,
				"the archive may have been changed",
				"umono.tar.gz does not match checksums.txt",
			},
			absent: []string{
				"Status code:",
			},
		},
		{
			name:  "local_error",
			round: service.UpdateCheckRound{At: at, Host: "api.github.com", OK: false, Error: service.UpdateCheckLocalError, Message: "rename umono: permission denied"},
			want: []string{
				`id="updates-last-check-error"`,
				"Look at the server of the site.",
				"rename umono: permission denied",
			},
			absent: []string{
				"Status code:",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, db := newAdminAPIUpdatesApp(t, "0.11.2")

			round := tc.round
			saveAdminAPIUpdateState(t, db, service.UpdateCheckState{LastCheck: &round, Available: "0.11.2"})

			body := getUpdatesPage(t, app)

			for _, want := range tc.want {
				if !strings.Contains(body, want) {
					t.Errorf("the page has no %q", want)
				}
			}

			for _, absent := range tc.absent {
				if strings.Contains(body, absent) {
					t.Errorf("the page has %q", absent)
				}
			}
		})
	}
}

// TestUpdatesPageStatus checks that the Updates page shows the installed and
// the available version and warns that the minor of the site gets no more
// updates.
func TestUpdatesPageStatus(t *testing.T) {
	app, db := newAdminAPIUpdatesApp(t, "0.11.2")

	saveAdminAPIUpdateState(t, db, service.UpdateCheckState{
		LastCheck: &service.UpdateCheckRound{
			At:   time.Date(2026, time.November, 28, 9, 0, 0, 0, time.UTC),
			Host: "api.github.com",
			OK:   true,
		},
		Available: "0.12.0",
	})

	body := getUpdatesPage(t, app)

	for _, want := range []string{
		`id="updates-installed"`,
		"v0.11.2",
		"v0.12.0",
		"The minor version of this site no longer gets updates",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page has no %q", want)
		}
	}

	for _, absent := range []string{
		`id="updates-development-build"`,
		`id="updates-dev-mode"`,
	} {
		if strings.Contains(body, absent) {
			t.Errorf("the page has %q", absent)
		}
	}
}

// TestUpdatesPageRestartPending checks that the Updates page tells the admin
// that an update waits for a restart.
func TestUpdatesPageRestartPending(t *testing.T) {
	app, _ := newAdminAPIUpdatesApp(t, "0.11.2")

	body := getUpdatesPage(t, app)
	if strings.Contains(body, `id="updates-restart-pending"`) {
		t.Errorf("the page has the notice of an update that waits for a restart")
	}

	if err := os.WriteFile(".update-pending", []byte(`{"version":"v0.11.3"}`), 0o600); err != nil {
		t.Fatalf("write the marker of the update: %v", err)
	}

	body = getUpdatesPage(t, app)

	for _, want := range []string{
		`id="updates-restart-pending"`,
		"v0.11.3",
		"v0.11.2",
		"umono restart",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page has no %q", want)
		}
	}
}

// TestUpdatesPageHistory checks that the Updates page lists the applied
// updates, the newest first.
func TestUpdatesPageHistory(t *testing.T) {
	app, db := newAdminAPIUpdatesApp(t, "0.11.2")

	body := getUpdatesPage(t, app)
	if !strings.Contains(body, "No update has been applied yet.") {
		t.Errorf("the page has no %q", "No update has been applied yet.")
	}

	history := repository.NewAppliedUpdateRepository(db)
	if err := history.Add("0.11.1", time.Date(2026, time.November, 20, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("add the applied update: %v", err)
	}
	if err := history.Add("0.11.2", time.Date(2026, time.November, 21, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("add the applied update: %v", err)
	}

	body = getUpdatesPage(t, app)

	older := "https://github.com/umono-cms/umono/releases/tag/v0.11.1"
	newer := "https://github.com/umono-cms/umono/releases/tag/v0.11.2"

	for _, want := range []string{older, newer} {
		if !strings.Contains(body, want) {
			t.Errorf("the page has no %q", want)
		}
	}

	if strings.Contains(body, "No update has been applied yet.") {
		t.Errorf("the page has %q", "No update has been applied yet.")
	}

	newerIndex := strings.Index(body, newer)
	olderIndex := strings.Index(body, older)
	if newerIndex >= olderIndex {
		t.Errorf("the newest update is at %d, the older one at %d, want the newest first", newerIndex, olderIndex)
	}
}

// TestUpdatesPageOfADevelopmentBuild checks that the Updates page tells the
// admin that a development build does not check for updates.
func TestUpdatesPageOfADevelopmentBuild(t *testing.T) {
	app, _ := newAdminAPIUpdatesApp(t, "dev")

	body := getUpdatesPage(t, app)

	for _, want := range []string{
		`id="updates-development-build"`,
		"This is a development build",
		`id="settings-updates-form"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page has no %q", want)
		}
	}

	if strings.Contains(body, `id="updates-dev-mode"`) {
		t.Errorf("the page has %q", `id="updates-dev-mode"`)
	}
}

// TestUpdatesPageInTheThemeDevMode checks that the Updates page tells the
// admin that the theme development mode does not check for updates.
func TestUpdatesPageInTheThemeDevMode(t *testing.T) {
	app, _, _ := newUpdateCheckApp(t, "0.11.2", t.TempDir())

	body := getUpdatesPage(t, app)

	for _, want := range []string{
		`id="updates-dev-mode"`,
		"Theme development mode is on",
		`id="settings-updates-form"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the page has no %q", want)
		}
	}

	if strings.Contains(body, `id="updates-development-build"`) {
		t.Errorf("the page has %q", `id="updates-development-build"`)
	}
}
