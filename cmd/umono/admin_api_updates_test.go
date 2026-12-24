package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/repository"
	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/sqlite"
	"gorm.io/gorm"
)

// newAdminAPIUpdatesApp builds the app of the given version in a temporary
// working directory and returns it with its database.
func newAdminAPIUpdatesApp(t *testing.T, version string) (*umonoApp, *gorm.DB) {
	t.Helper()

	oldVersion := umono.Version
	umono.Version = version
	t.Cleanup(func() {
		umono.Version = oldVersion
	})

	return newTestApp(t)
}

// createAdminAPIToken creates a token of the Admin API with the scope
// updates:read in db and returns the token and its row.
func createAdminAPIToken(t *testing.T, db *gorm.DB) (string, models.AdminAPIToken) {
	t.Helper()

	token, row, err := service.NewAdminAPITokenService(repository.NewAdminAPITokenRepository(db)).Create(service.AdminAPITokenInput{
		Name:   "Monitor",
		Scopes: []string{service.AdminAPIScopeUpdatesRead},
		Expiry: service.AdminAPITokenExpiry1Year,
	})
	if err != nil {
		t.Fatalf("create the token of the Admin API: %v", err)
	}

	return token, row
}

// getAdminAPI sends GET path with the given Authorization and Cookie
// headers, each only when it is not "", and returns the response.
func getAdminAPI(t *testing.T, app http.Handler, path, authorization, cookie string) *http.Response {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, path, nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}

	return serve(t, app, req)
}

// TestAdminAPIUpdatesWithoutAToken checks that the requests without a token
// of the Admin API are refused with 401.
func TestAdminAPIUpdatesWithoutAToken(t *testing.T) {
	app, _ := newAdminAPIUpdatesApp(t, "0.11.2")

	cookie := loginCookie(t, app)

	for _, tc := range []struct {
		name          string
		path          string
		authorization string
		cookie        string
	}{
		{name: "no header", path: "/_api/admin/v1/updates"},
		{name: "session cookie", path: "/_api/admin/v1/updates", cookie: cookie},
		{name: "basic", path: "/_api/admin/v1/updates", authorization: "Basic YWRtaW46cGFzc3dvcmQ="},
		{name: "empty bearer", path: "/_api/admin/v1/updates", authorization: "Bearer "},
		{name: "unknown path", path: "/_api/admin/v1/unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := getAdminAPI(t, app, tc.path, tc.authorization, tc.cookie)
			readBody(t, res)

			if res.StatusCode != http.StatusUnauthorized {
				t.Fatalf("got status %d, want %d", res.StatusCode, http.StatusUnauthorized)
			}
			if got, want := res.Header.Get("WWW-Authenticate"), "Bearer"; got != want {
				t.Fatalf("got WWW-Authenticate %q, want %q", got, want)
			}
		})
	}
}

// TestAdminAPIUpdatesWithAnInvalidToken checks that the requests with a
// token that is not recognized, was revoked or has expired are refused with
// 401.
func TestAdminAPIUpdatesWithAnInvalidToken(t *testing.T) {
	app, db := newAdminAPIUpdatesApp(t, "0.11.2")

	unknown := "umono_" + strings.Repeat("0", 64)

	revokedToken, revokedRow := createAdminAPIToken(t, db)
	if err := service.NewAdminAPITokenService(repository.NewAdminAPITokenRepository(db)).Revoke(revokedRow.ID); err != nil {
		t.Fatalf("revoke the token of the Admin API: %v", err)
	}

	expiredToken, expiredRow := createAdminAPIToken(t, db)
	if result := db.Model(&models.AdminAPIToken{}).Where("id = ?", expiredRow.ID).
		Update("expires_at", time.Now().Add(-time.Minute)); result.Error != nil {
		t.Fatalf("expire the token of the Admin API: %v", result.Error)
	}

	for _, tc := range []struct {
		name          string
		authorization string
	}{
		{name: "unknown", authorization: "Bearer " + unknown},
		{name: "revoked", authorization: "Bearer " + revokedToken},
		{name: "expired", authorization: "Bearer " + expiredToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := getAdminAPI(t, app, "/_api/admin/v1/updates", tc.authorization, "")
			readBody(t, res)

			if res.StatusCode != http.StatusUnauthorized {
				t.Fatalf("got status %d, want %d", res.StatusCode, http.StatusUnauthorized)
			}
			if got, want := res.Header.Get("WWW-Authenticate"), `Bearer error="invalid_token"`; got != want {
				t.Fatalf("got WWW-Authenticate %q, want %q", got, want)
			}
		})
	}
}

// TestAdminAPIUpdatesWithoutTheScope checks that the requests with a token
// that does not carry the scope updates:read are refused with 403.
func TestAdminAPIUpdatesWithoutTheScope(t *testing.T) {
	app, db := newAdminAPIUpdatesApp(t, "0.11.2")

	token := "umono_" + strings.Repeat("a", 64)
	if result := db.Create(&models.AdminAPIToken{
		Name:      "Pages",
		Scopes:    "pages:read",
		TokenHash: service.HashAdminAPIToken(token),
		CreatedAt: time.Now(),
	}); result.Error != nil {
		t.Fatalf("create the token of the Admin API: %v", result.Error)
	}

	res := getAdminAPI(t, app, "/_api/admin/v1/updates", "Bearer "+token, "")
	readBody(t, res)

	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("got status %d, want %d", res.StatusCode, http.StatusForbidden)
	}
	if got, want := res.Header.Get("WWW-Authenticate"), `Bearer error="insufficient_scope", scope="updates:read"`; got != want {
		t.Fatalf("got WWW-Authenticate %q, want %q", got, want)
	}
}

// TestAdminAPIUpdatesWithAToken checks that a request with a token of the
// Admin API gets the status of the updates as JSON, and that the use of the
// token is recorded.
func TestAdminAPIUpdatesWithAToken(t *testing.T) {
	app, db := newAdminAPIUpdatesApp(t, "0.11.2")

	token, row := createAdminAPIToken(t, db)

	res := getAdminAPI(t, app, "/_api/admin/v1/updates", "Bearer "+token, "")
	body := readBody(t, res)

	if res.StatusCode != http.StatusOK {
		t.Fatalf("got status %d, want %d", res.StatusCode, http.StatusOK)
	}
	if got, want := res.Header.Get("Content-Type"), "application/json"; got != want {
		t.Fatalf("got Content-Type %q, want %q", got, want)
	}
	if !json.Valid([]byte(body)) {
		t.Fatalf("the body is not valid JSON:\n%s", body)
	}
	if got := res.Header.Get("WWW-Authenticate"); got != "" {
		t.Fatalf("got WWW-Authenticate %q, want none", got)
	}

	var stored models.AdminAPIToken
	if err := db.First(&stored, row.ID).Error; err != nil {
		t.Fatalf("load the token of the Admin API: %v", err)
	}
	if stored.LastUsedAt == nil {
		t.Fatal("the token of the Admin API has no last use")
	}

	lowerRes := getAdminAPI(t, app, "/_api/admin/v1/updates", "bearer "+token, "")
	readBody(t, lowerRes)
	if lowerRes.StatusCode != http.StatusOK {
		t.Fatalf("got status %d, want %d", lowerRes.StatusCode, http.StatusOK)
	}

	unknownRes := getAdminAPI(t, app, "/_api/admin/v1/unknown", "Bearer "+token, "")
	readBody(t, unknownRes)
	if unknownRes.StatusCode != http.StatusNotFound {
		t.Fatalf("got status %d, want %d", unknownRes.StatusCode, http.StatusNotFound)
	}
}

// saveAdminAPIUpdateState stores state as the state of the update checks.
func saveAdminAPIUpdateState(t *testing.T, db *gorm.DB, state service.UpdateCheckState) {
	t.Helper()

	data, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal the state: %v", err)
	}
	if err := repository.NewOptionRepository(db).SaveOption(service.UpdateCheckStateOptionKey, string(data)); err != nil {
		t.Fatalf("save the state: %v", err)
	}
}

// checkAdminAPIUpdates requests GET /_api/admin/v1/updates with token and
// compares the JSON body with want, ignoring the order of the keys.
func checkAdminAPIUpdates(t *testing.T, app http.Handler, token, want string) {
	t.Helper()

	res := getAdminAPI(t, app, "/_api/admin/v1/updates", "Bearer "+token, "")
	body := readBody(t, res)

	if res.StatusCode != http.StatusOK {
		t.Fatalf("got status %d, want %d", res.StatusCode, http.StatusOK)
	}

	var got any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("unmarshal the body: %v\n%s", err, body)
	}

	var expected any
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatalf("unmarshal the wanted body: %v\n%s", err, want)
	}

	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("got the body\n%s\nwant\n%s", body, want)
	}
}

// TestAdminAPIUpdatesAnswer checks that the answer of the Admin API about the
// updates tells the admin what the status of the updates is.
func TestAdminAPIUpdatesAnswer(t *testing.T) {
	at := time.Date(2026, time.November, 28, 9, 0, 0, 0, time.UTC)
	ok := &service.UpdateCheckRound{At: at, Host: "api.github.com", OK: true}
	longAgo := time.Date(2026, time.January, 1, 9, 0, 0, 0, time.UTC)
	recently := time.Now().Add(-47 * time.Hour)

	for _, tc := range []struct {
		name     string
		version  string
		settings func(*service.UpdateSettings)
		state    service.UpdateCheckState
		marker   string
		history  []string
		want     string
	}{
		{
			name:    "nothing",
			version: "0.11.2",
			state:   service.UpdateCheckState{LastCheck: ok, Available: "0.11.2"},
			want:    `{"attention":false,"reasons":[],"checks_enabled":true,"installed":"0.11.2","available":"0.11.2","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":true},"history":[]}`,
		},
		{
			name:    "blocked at check",
			version: "0.11.2",
			state: service.UpdateCheckState{
				LastCheck: ok,
				Available: "0.11.3",
				Blocked:   &service.UpdateBlocked{Version: "0.11.3", Stage: service.UpdateStageCheck, Reason: "theme", Detail: "folio: a rule"},
			},
			want: `{"attention":true,"reasons":["blocked"],"checks_enabled":true,"installed":"0.11.2","available":"0.11.3","blocked":{"version":"0.11.3","stage":"check","reason":"theme","detail":"folio: a rule"},"minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":true},"history":[]}`,
		},
		{
			name:    "blocked at rollback",
			version: "0.11.2",
			state: service.UpdateCheckState{
				LastCheck: ok,
				Available: "0.11.3",
				Blocked:   &service.UpdateBlocked{Version: "0.11.3", Stage: service.UpdateStageRollback, Reason: "migration", Detail: "v0.11.3_1-pages: no such column"},
			},
			want: `{"attention":true,"reasons":["blocked"],"checks_enabled":true,"installed":"0.11.2","available":"0.11.3","blocked":{"version":"0.11.3","stage":"rollback","reason":"migration","detail":"v0.11.3_1-pages: no such column"},"minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":true},"history":[]}`,
		},
		{
			name:    "minor unsupported",
			version: "0.11.2",
			state:   service.UpdateCheckState{LastCheck: ok, Available: "0.12.0"},
			want:    `{"attention":true,"reasons":["minor_unsupported"],"checks_enabled":true,"installed":"0.11.2","available":"0.12.0","minor_supported":false,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":true},"history":[]}`,
		},
		{
			name:    "check failing",
			version: "0.11.2",
			state: service.UpdateCheckState{
				LastCheck:     &service.UpdateCheckRound{At: at, Host: "api.github.com", Error: service.UpdateCheckUnreachable},
				LastSuccessAt: &longAgo,
			},
			want: `{"attention":true,"reasons":["check_failing"],"checks_enabled":true,"installed":"0.11.2","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":false,"error":"unreachable"},"history":[]}`,
		},
		{
			name:    "check failing since the first failed round",
			version: "0.11.2",
			state: service.UpdateCheckState{
				LastCheck:    &service.UpdateCheckRound{At: at, Host: "api.github.com", Error: service.UpdateCheckUnreachable},
				FailingSince: &longAgo,
			},
			want: `{"attention":true,"reasons":["check_failing"],"checks_enabled":true,"installed":"0.11.2","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":false,"error":"unreachable"},"history":[]}`,
		},
		{
			name:    "check failing for less than 48 hours",
			version: "0.11.2",
			state: service.UpdateCheckState{
				LastCheck:     &service.UpdateCheckRound{At: at, Host: "api.github.com", Error: service.UpdateCheckUnreachable},
				LastSuccessAt: &recently,
			},
			want: `{"attention":false,"reasons":[],"checks_enabled":true,"installed":"0.11.2","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":false,"error":"unreachable"},"history":[]}`,
		},
		{
			name:    "unverified release",
			version: "0.11.2",
			state:   service.UpdateCheckState{LastCheck: ok, Available: "0.11.3", UnverifiedRelease: "0.11.3"},
			want:    `{"attention":true,"reasons":["unverified_release"],"checks_enabled":true,"installed":"0.11.2","available":"0.11.3","unverified_release":{"version":"0.11.3"},"minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":true},"history":[]}`,
		},
		{
			name:    "patch available",
			version: "0.11.2",
			settings: func(s *service.UpdateSettings) {
				s.AutoApplyPatches = false
			},
			state: service.UpdateCheckState{LastCheck: ok, Available: "0.11.3"},
			want:  `{"attention":true,"reasons":["patch_available"],"checks_enabled":true,"installed":"0.11.2","available":"0.11.3","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":true},"history":[]}`,
		},
		{
			name:    "restart pending",
			version: "0.11.2",
			state:   service.UpdateCheckState{LastCheck: ok, Available: "0.11.3"},
			marker:  `{"version":"v0.11.3"}`,
			want:    `{"attention":true,"reasons":["restart_pending"],"checks_enabled":true,"installed":"0.11.2","available":"0.11.3","restart_pending":{"version":"0.11.3"},"minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":true},"history":[]}`,
		},
		{
			name:    "applied updates",
			version: "0.11.2",
			state:   service.UpdateCheckState{LastCheck: ok, Available: "0.11.2"},
			history: []string{"0.11.0", "0.11.1", "0.11.2"},
			want:    `{"attention":false,"reasons":[],"checks_enabled":true,"installed":"0.11.2","available":"0.11.2","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":true},"history":[{"version":"0.11.2","at":"2026-11-22T09:00:00Z"},{"version":"0.11.1","at":"2026-11-21T09:00:00Z"},{"version":"0.11.0","at":"2026-11-20T09:00:00Z"}]}`,
		},
		{
			name:    "checks disabled",
			version: "0.11.2",
			settings: func(s *service.UpdateSettings) {
				s.ChecksEnabled = false
			},
			state: service.UpdateCheckState{LastCheck: ok, Available: "0.11.2"},
			want:  `{"attention":false,"reasons":[],"checks_enabled":false,"installed":"0.11.2","available":"0.11.2","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":true},"history":[]}`,
		},
		{
			name:    "a stuck and unverified release installed by hand",
			version: "0.11.3",
			settings: func(s *service.UpdateSettings) {
				s.ChecksEnabled = false
			},
			state: service.UpdateCheckState{
				LastCheck:         ok,
				Available:         "0.11.3",
				Blocked:           &service.UpdateBlocked{Version: "0.11.3", Stage: service.UpdateStageRollback, Reason: "crash", Detail: "d"},
				UnverifiedRelease: "0.11.3",
			},
			want: `{"attention":false,"reasons":[],"checks_enabled":false,"installed":"0.11.3","available":"0.11.3","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":true},"history":[]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, db := newAdminAPIUpdatesApp(t, tc.version)
			token, _ := createAdminAPIToken(t, db)

			if tc.settings != nil {
				options := service.NewOptionService(repository.NewOptionRepository(db), nil)
				s := service.DefaultUpdateSettings()
				tc.settings(&s)
				if err := options.SaveUpdateSettings(s); err != nil {
					t.Fatalf("save the update settings: %v", err)
				}
			}

			saveAdminAPIUpdateState(t, db, tc.state)

			if tc.marker != "" {
				if err := os.WriteFile(".update-pending", []byte(tc.marker), 0o600); err != nil {
					t.Fatalf("write the marker of the update: %v", err)
				}
			}

			history := repository.NewAppliedUpdateRepository(db)
			for i, version := range tc.history {
				if err := history.Add(version, time.Date(2026, time.November, 20+i, 9, 0, 0, 0, time.UTC)); err != nil {
					t.Fatalf("add the applied update %s: %v", version, err)
				}
			}

			checkAdminAPIUpdates(t, app, token, tc.want)
		})
	}
}

// TestAdminAPIUpdatesLastCheck checks that the answer of the Admin API tells
// the admin the kind of the failure of the last round of the update checks.
func TestAdminAPIUpdatesLastCheck(t *testing.T) {
	at := time.Date(2026, time.November, 28, 9, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name  string
		round service.UpdateCheckRound
		want  string
	}{
		{
			name:  "ok",
			round: service.UpdateCheckRound{At: at, Host: "api.github.com", OK: true},
			want:  `{"attention":false,"reasons":[],"checks_enabled":true,"installed":"0.11.2","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":true},"history":[]}`,
		},
		{
			name:  "unreachable",
			round: service.UpdateCheckRound{At: at, Host: "api.github.com", OK: false, Error: service.UpdateCheckUnreachable, Status: 500, Message: "the error itself"},
			want:  `{"attention":false,"reasons":[],"checks_enabled":true,"installed":"0.11.2","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":false,"error":"unreachable"},"history":[]}`,
		},
		{
			name:  "http_error",
			round: service.UpdateCheckRound{At: at, Host: "api.github.com", OK: false, Error: service.UpdateCheckHTTPError, Status: 403, Message: "the error itself"},
			want:  `{"attention":false,"reasons":[],"checks_enabled":true,"installed":"0.11.2","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":false,"error":"http_error","status":403},"history":[]}`,
		},
		{
			name:  "too_large",
			round: service.UpdateCheckRound{At: at, Host: "api.github.com", OK: false, Error: service.UpdateCheckTooLarge, Status: 500, Message: "the error itself"},
			want:  `{"attention":false,"reasons":[],"checks_enabled":true,"installed":"0.11.2","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":false,"error":"too_large"},"history":[]}`,
		},
		{
			name:  "invalid_response",
			round: service.UpdateCheckRound{At: at, Host: "api.github.com", OK: false, Error: service.UpdateCheckInvalidResponse, Status: 500, Message: "the error itself"},
			want:  `{"attention":false,"reasons":[],"checks_enabled":true,"installed":"0.11.2","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":false,"error":"invalid_response"},"history":[]}`,
		},
		{
			name:  "checksum_mismatch",
			round: service.UpdateCheckRound{At: at, Host: "api.github.com", OK: false, Error: service.UpdateCheckChecksumMismatch, Status: 500, Message: "the error itself"},
			want:  `{"attention":false,"reasons":[],"checks_enabled":true,"installed":"0.11.2","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":false,"error":"checksum_mismatch"},"history":[]}`,
		},
		{
			name:  "local_error",
			round: service.UpdateCheckRound{At: at, Host: "api.github.com", OK: false, Error: service.UpdateCheckLocalError, Status: 500, Message: "the error itself"},
			want:  `{"attention":false,"reasons":[],"checks_enabled":true,"installed":"0.11.2","minor_supported":true,"last_check":{"at":"2026-11-28T09:00:00Z","host":"api.github.com","ok":false,"error":"local_error"},"history":[]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, db := newAdminAPIUpdatesApp(t, "0.11.2")
			token, _ := createAdminAPIToken(t, db)

			round := tc.round
			saveAdminAPIUpdateState(t, db, service.UpdateCheckState{LastCheck: &round})

			checkAdminAPIUpdates(t, app, token, tc.want)
		})
	}
}

// TestAdminAPIUpdatesOfADevelopmentBuild checks that the answer of the Admin
// API reports that a development build does not check for updates.
func TestAdminAPIUpdatesOfADevelopmentBuild(t *testing.T) {
	app, db := newAdminAPIUpdatesApp(t, "dev")
	token, _ := createAdminAPIToken(t, db)

	saveAdminAPIUpdateState(t, db, service.UpdateCheckState{Available: "0.12.0"})

	checkAdminAPIUpdates(t, app, token, `{"attention":false,"reasons":[],"checks_enabled":false,"installed":"dev","available":"0.12.0","minor_supported":true,"history":[]}`)
}

// TestAdminAPIUpdatesInTheThemeDevMode checks that the answer of the Admin
// API reports that the theme dev mode does not check for updates.
func TestAdminAPIUpdatesInTheThemeDevMode(t *testing.T) {
	app, _, _ := newUpdateCheckApp(t, "0.11.2", t.TempDir())

	db, err := gorm.Open(sqlite.Open("umono.db"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	token, _ := createAdminAPIToken(t, db)

	saveAdminAPIUpdateState(t, db, service.UpdateCheckState{Available: "0.12.0"})

	checkAdminAPIUpdates(t, app, token, `{"attention":false,"reasons":[],"checks_enabled":false,"installed":"0.11.2","available":"0.12.0","minor_supported":false,"history":[]}`)
}
