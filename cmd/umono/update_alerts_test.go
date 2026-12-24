package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/repository"
	"github.com/umono-cms/umono/internal/service"
)

// dismissUpdateNotice posts the dismissal of the notice of the applied
// update of version as htmx and returns the status and the body.
func dismissUpdateNotice(t *testing.T, app http.Handler, cookie, version string) (int, string) {
	t.Helper()

	form := url.Values{"version": {version}}
	req := httptest.NewRequest(http.MethodPost, "/admin/settings/updates/notice/dismiss", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	req.Header.Set("Cookie", cookie)

	res := serve(t, app, req)
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	return res.StatusCode, string(body)
}

// TestUpdateAlertsOfAStuckUpdate checks that every page of the admin
// interface shows the alert of a stuck update, with the ways out of the
// reason of the stuck update.
func TestUpdateAlertsOfAStuckUpdate(t *testing.T) {
	for _, tc := range []struct {
		name    string
		blocked service.UpdateBlocked
		want    []string
		absent  []string
	}{
		{
			name:    "theme at check",
			blocked: service.UpdateBlocked{Version: "0.11.3", Stage: service.UpdateStageCheck, Reason: "theme", Detail: "folio: a rule"},
			want: []string{
				`id="update-alert-theme-ways"`,
				"umono upgrade --allow-theme-break",
				"folio: a rule",
				"An active theme does not pass the checks of the new version.",
			},
			absent: []string{
				`id="update-alert-retry"`,
				`id="update-alert-rollback"`,
			},
		},
		{
			name:    "migration at check",
			blocked: service.UpdateBlocked{Version: "0.11.3", Stage: service.UpdateStageCheck, Reason: "migration", Detail: "v0.11.3_1-pages: no such column"},
			want: []string{
				`id="update-alert-retry"`,
				"A migration of the database failed.",
				"v0.11.3_1-pages: no such column",
			},
			absent: []string{
				`id="update-alert-theme-ways"`,
				`id="update-alert-rollback"`,
			},
		},
		{
			name:    "unknown reason at check",
			blocked: service.UpdateBlocked{Version: "0.11.3", Stage: service.UpdateStageCheck, Reason: "future_kind"},
			want: []string{
				`id="update-alert-retry"`,
				"<code>future_kind</code>",
			},
			absent: []string{
				`id="update-alert-theme-ways"`,
				`id="update-alert-rollback"`,
			},
		},
		{
			name:    "theme at rollback",
			blocked: service.UpdateBlocked{Version: "0.11.3", Stage: service.UpdateStageRollback, Reason: "theme", Detail: "folio: a rule"},
			want: []string{
				`id="update-alert-rollback"`,
				"folio: a rule",
			},
			absent: []string{
				`id="update-alert-theme-ways"`,
				`id="update-alert-retry"`,
			},
		},
		{
			name:    "crash at rollback",
			blocked: service.UpdateBlocked{Version: "0.11.3", Stage: service.UpdateStageRollback, Reason: "crash"},
			want: []string{
				`id="update-alert-rollback"`,
				"The new version stopped unexpectedly while starting.",
			},
			absent: []string{
				`id="update-alert-theme-ways"`,
				`id="update-alert-retry"`,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, db := newAdminAPIUpdatesApp(t, "0.11.2")
			cookie := loginCookie(t, app)

			saveAdminAPIUpdateState(t, db, service.UpdateCheckState{Available: "0.11.3", Blocked: &tc.blocked})

			for _, path := range []string{"/admin", "/admin/settings/general", "/admin/media"} {
				status, body := get(t, app, path, cookie, false)
				if status != http.StatusOK {
					t.Errorf("%s: got status %d, want %d", path, status, http.StatusOK)
					continue
				}

				for _, want := range []string{`id="update-alert-blocked"`, `href="/admin/settings/updates"`, "v0.11.2", "v0.11.3"} {
					if !strings.Contains(body, want) {
						t.Errorf("%s: the page has no %q", path, want)
					}
				}

				for _, want := range tc.want {
					if !strings.Contains(body, want) {
						t.Errorf("%s: the page has no %q", path, want)
					}
				}

				for _, absent := range tc.absent {
					if strings.Contains(body, absent) {
						t.Errorf("%s: the page has %q", path, absent)
					}
				}

				if strings.Contains(body, "/admin/settings/updates/notice/dismiss") {
					t.Errorf("%s: the page has a form to dismiss the notice", path)
				}
			}
		})
	}
}

// TestUpdateAlertsNotices checks that the admin interface shows the notices
// of the updates that ask for the attention of the admin.
func TestUpdateAlertsNotices(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings func(*service.UpdateSettings)
		state    service.UpdateCheckState
		want     string
	}{
		{
			name:  "nothing",
			state: service.UpdateCheckState{Available: "0.11.2"},
			want:  "",
		},
		{
			name:  "minor unsupported",
			state: service.UpdateCheckState{Available: "0.12.0"},
			want:  `id="update-alert-minor-unsupported"`,
		},
		{
			name:  "unverified release",
			state: service.UpdateCheckState{Available: "0.11.3", UnverifiedRelease: "0.11.3"},
			want:  `id="update-alert-unverified-release"`,
		},
		{
			name: "patch available",
			settings: func(s *service.UpdateSettings) {
				s.AutoApplyPatches = false
			},
			state: service.UpdateCheckState{Available: "0.11.3"},
			want:  `id="update-alert-patch-available"`,
		},
		{
			name:  "another major",
			state: service.UpdateCheckState{Available: "1.0.0"},
			want:  "",
		},
		{
			name: "a stuck and unverified release installed by hand",
			settings: func(s *service.UpdateSettings) {
				s.ChecksEnabled = false
			},
			state: service.UpdateCheckState{
				Available:         "0.11.2",
				Blocked:           &service.UpdateBlocked{Version: "0.11.2", Stage: service.UpdateStageRollback, Reason: "crash"},
				UnverifiedRelease: "0.11.2",
			},
			want: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, db := newAdminAPIUpdatesApp(t, "0.11.2")
			cookie := loginCookie(t, app)

			if tc.settings != nil {
				s := service.DefaultUpdateSettings()
				tc.settings(&s)
				if err := service.NewOptionService(repository.NewOptionRepository(db), nil).SaveUpdateSettings(s); err != nil {
					t.Fatalf("save the update settings: %v", err)
				}
			}

			saveAdminAPIUpdateState(t, db, tc.state)

			status, body := get(t, app, "/admin", cookie, false)
			if status != http.StatusOK {
				t.Fatalf("got status %d, want %d", status, http.StatusOK)
			}

			if tc.want == "" {
				if strings.Contains(body, `id="update-alerts"`) {
					t.Errorf("the page has the alerts of the updates")
				}
				return
			}

			if !strings.Contains(body, tc.want) {
				t.Errorf("the page has no %q", tc.want)
			}
			if !strings.Contains(body, `href="/admin/settings/updates"`) {
				t.Errorf("the page has no link to the updates page")
			}
			if strings.Contains(body, `id="update-alert-blocked"`) {
				t.Errorf("the page has the alert of a stuck update")
			}
		})
	}
}

// TestUpdateAlertsOfADevelopmentBuild checks that a development build shows
// no alert of the updates.
func TestUpdateAlertsOfADevelopmentBuild(t *testing.T) {
	app, db := newAdminAPIUpdatesApp(t, "dev")
	cookie := loginCookie(t, app)

	saveAdminAPIUpdateState(t, db, service.UpdateCheckState{
		Available: "0.12.0",
		Blocked:   &service.UpdateBlocked{Version: "0.12.0", Stage: service.UpdateStageCheck, Reason: "theme"},
	})

	status, body := get(t, app, "/admin", cookie, false)
	if status != http.StatusOK {
		t.Fatalf("got status %d, want %d", status, http.StatusOK)
	}

	if strings.Contains(body, `id="update-alerts"`) {
		t.Errorf("the page has the alerts of the updates")
	}
}

// TestUpdateAlertsAppliedNotice checks that the notice of the applied update
// shows until the admin dismisses it.
func TestUpdateAlertsAppliedNotice(t *testing.T) {
	app, db := newAdminAPIUpdatesApp(t, "0.11.2")
	cookie := loginCookie(t, app)

	if err := repository.NewAppliedUpdateRepository(db).Add("0.11.2", time.Date(2026, time.November, 20, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("add the applied update: %v", err)
	}

	status, body := get(t, app, "/admin", cookie, false)
	if status != http.StatusOK {
		t.Fatalf("got status %d, want %d", status, http.StatusOK)
	}
	for _, want := range []string{`id="update-alert-applied"`, "v0.11.2", "https://github.com/umono-cms/umono/releases/tag/v0.11.2"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page has no %q", want)
		}
	}

	status, body = dismissUpdateNotice(t, app, cookie, "0.11.2")
	if status != http.StatusOK {
		t.Errorf("dismiss the notice: got status %d, want %d", status, http.StatusOK)
	}
	if body != "" {
		t.Errorf("dismiss the notice: got body %q, want empty", body)
	}

	status, body = get(t, app, "/admin", cookie, false)
	if status != http.StatusOK {
		t.Fatalf("got status %d, want %d", status, http.StatusOK)
	}
	if strings.Contains(body, `id="update-alert-applied"`) {
		t.Errorf("the page has the notice of the applied update")
	}

	status, body = get(t, app, "/admin/settings/updates", cookie, false)
	if status != http.StatusOK {
		t.Fatalf("got status %d, want %d", status, http.StatusOK)
	}
	for _, want := range []string{`id="updates-history"`, "v0.11.2"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page has no %q", want)
		}
	}

	status, _ = dismissUpdateNotice(t, app, cookie, "")
	if status != http.StatusBadRequest {
		t.Errorf("dismiss the notice without a version: got status %d, want %d", status, http.StatusBadRequest)
	}
}

// TestUpdateAlertsInTheHTMXAnswerOfEverySection: the icons of the sections
// load a section into the body with htmx and no HX-Target. Every such answer
// carries the alert of a stuck update.
func TestUpdateAlertsInTheHTMXAnswerOfEverySection(t *testing.T) {
	app, db := newAdminAPIUpdatesApp(t, "0.11.2")
	cookie := loginCookie(t, app)

	saveAdminAPIUpdateState(t, db, service.UpdateCheckState{Available: "0.11.3", Blocked: &service.UpdateBlocked{Version: "0.11.3", Stage: service.UpdateStageCheck, Reason: "theme", Detail: "folio: a rule"}})

	for _, path := range []string{"/admin", "/admin/media", "/admin/context", "/admin/system", "/admin/settings"} {
		t.Run(path, func(t *testing.T) {
			requested := path

			var status int
			var body string

			for i := 0; i < 5; i++ {
				req := httptest.NewRequest(http.MethodGet, requested, nil)
				req.Header.Set("Cookie", cookie)
				req.Header.Set("HX-Request", "true")

				res := serve(t, app, req)
				status = res.StatusCode
				location := res.Header.Get("Location")
				body = readBody(t, res)

				switch status {
				case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
					if location == "" {
						t.Fatalf("%s: got status %d and no Location", requested, status)
					}
					requested = location
					continue
				}

				if status != http.StatusOK {
					t.Fatalf("%s: got status %d, want %d", requested, status, http.StatusOK)
				}

				if !strings.Contains(body, `id="update-alert-blocked"`) {
					t.Errorf("%s: the answer has no alert of the stuck update", requested)
				}

				return
			}

			t.Fatalf("%s: too many redirects", requested)
		})
	}
}
