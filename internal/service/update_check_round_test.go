package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/umono-cms/trust"
	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/repository"
	"github.com/umono-cms/umono/internal/sqlite"
	"gorm.io/gorm"
)

// updateCheckLog records the lines of a logf of a test service.
type updateCheckLog struct {
	mu    sync.Mutex
	lines []string
}

// add records a line.
func (l *updateCheckLog) add(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.lines = append(l.lines, line)
}

// snapshot returns a copy of the recorded lines.
func (l *updateCheckLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]string(nil), l.lines...)
}

// newUpdateCheckTestDB returns a database of its own. It is a shared cache
// in memory database, so that a goroutine and the test share the same data.
func newUpdateCheckTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))

	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.Option{}); err != nil {
		t.Fatalf("migrate options: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get the sql database: %v", err)
	}
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})

	return db
}

// newUpdateCheckTestService returns a service with a database of its own, a
// fixed clock and a logf that records the lines it is given.
func newUpdateCheckTestService(t *testing.T, version string) (*UpdateCheckService, *updateCheckLog, time.Time) {
	t.Helper()

	db := newUpdateCheckTestDB(t)
	repo := repository.NewOptionRepository(db)
	options := NewOptionService(repo, nil)

	at := time.Date(2024, time.May, 17, 10, 30, 0, 0, time.UTC)

	log := &updateCheckLog{}
	svc := NewUpdateCheckService(repo, options, version, false, LatestReleaseURL, trust.Release())
	svc.now = func() time.Time { return at }
	svc.logf = func(format string, args ...any) {
		log.add(fmt.Sprintf(format, args...))
	}

	return svc, log, at
}

// newUpdateCheckServer returns a server that answers with body and the number
// of requests it got.
func newUpdateCheckServer(t *testing.T, status int, body []byte) (*httptest.Server, *atomic.Int64) {
	t.Helper()

	requests := &atomic.Int64{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)

	return srv, requests
}

func serverHost(t *testing.T, rawURL string) string {
	t.Helper()

	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse %q: %v", rawURL, err)
	}

	return parsed.Host
}

func TestUpdateCheckRunRoundFindsPatch(t *testing.T) {
	srv, _ := newUpdateCheckServer(t, http.StatusOK, []byte(`{"tag_name":"v0.11.3"}`))

	svc, _, at := newUpdateCheckTestService(t, "0.11.2")
	svc.url = srv.URL

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}
	if got, want := state.LastCheck.Host, serverHost(t, srv.URL); got != want {
		t.Fatalf("LastCheck.Host = %q, want %q", got, want)
	}
	if !state.LastCheck.At.Equal(at) {
		t.Fatalf("LastCheck.At = %v, want %v", state.LastCheck.At, at)
	}
	if state.LastSuccessAt == nil {
		t.Fatalf("LastSuccessAt is nil, want the time of the round")
	}
	if !state.LastSuccessAt.Equal(at) {
		t.Fatalf("LastSuccessAt = %v, want %v", state.LastSuccessAt, at)
	}
	if got, want := state.Available, "0.11.3"; got != want {
		t.Fatalf("Available = %q, want %q", got, want)
	}
	if got, want := state.Target, "0.11.3"; got != want {
		t.Fatalf("Target = %q, want %q", got, want)
	}
}

func TestUpdateCheckRunRoundPatchSettingOff(t *testing.T) {
	srv, _ := newUpdateCheckServer(t, http.StatusOK, []byte(`{"tag_name":"v0.11.3"}`))

	svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
	svc.url = srv.URL

	settings := DefaultUpdateSettings()
	settings.AutoApplyPatches = false
	if err := svc.options.SaveUpdateSettings(settings); err != nil {
		t.Fatalf("SaveUpdateSettings: %v", err)
	}

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	state := svc.State()
	if got, want := state.Available, "0.11.3"; got != want {
		t.Fatalf("Available = %q, want %q", got, want)
	}
	if got, want := state.Target, ""; got != want {
		t.Fatalf("Target = %q, want %q", got, want)
	}
}

func TestUpdateCheckRunRoundMinor(t *testing.T) {
	t.Run("minors off", func(t *testing.T) {
		srv, _ := newUpdateCheckServer(t, http.StatusOK, []byte(`{"tag_name":"v0.12.0"}`))

		svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
		svc.url = srv.URL

		if err := svc.RunRound(context.Background()); err != nil {
			t.Fatalf("RunRound: %v", err)
		}

		state := svc.State()
		if got, want := state.Available, "0.12.0"; got != want {
			t.Fatalf("Available = %q, want %q", got, want)
		}
		if got, want := state.Target, ""; got != want {
			t.Fatalf("Target = %q, want %q", got, want)
		}
	})

	t.Run("minors on", func(t *testing.T) {
		srv, _ := newUpdateCheckServer(t, http.StatusOK, []byte(`{"tag_name":"v0.12.0"}`))

		svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
		svc.url = srv.URL

		settings := DefaultUpdateSettings()
		settings.AutoApplyMinors = true
		if err := svc.options.SaveUpdateSettings(settings); err != nil {
			t.Fatalf("SaveUpdateSettings: %v", err)
		}

		if err := svc.RunRound(context.Background()); err != nil {
			t.Fatalf("RunRound: %v", err)
		}

		state := svc.State()
		if got, want := state.Available, "0.12.0"; got != want {
			t.Fatalf("Available = %q, want %q", got, want)
		}
		if got, want := state.Target, "0.12.0"; got != want {
			t.Fatalf("Target = %q, want %q", got, want)
		}
	})
}

func TestUpdateCheckRunRoundAnotherMajorIsNotApplied(t *testing.T) {
	srv, _ := newUpdateCheckServer(t, http.StatusOK, []byte(`{"tag_name":"v1.0.0"}`))

	svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
	svc.url = srv.URL

	settings := DefaultUpdateSettings()
	settings.AutoApplyMinors = true
	if err := svc.options.SaveUpdateSettings(settings); err != nil {
		t.Fatalf("SaveUpdateSettings: %v", err)
	}

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	state := svc.State()
	if got, want := state.Available, "1.0.0"; got != want {
		t.Fatalf("Available = %q, want %q", got, want)
	}
	if got, want := state.Target, ""; got != want {
		t.Fatalf("Target = %q, want %q", got, want)
	}
}

func TestUpdateCheckRunRoundFailedRoundKeepsTheLastSuccess(t *testing.T) {
	srv, _ := newUpdateCheckServer(t, http.StatusOK, []byte(`{"tag_name":"v0.11.3"}`))

	svc, log, at := newUpdateCheckTestService(t, "0.11.2")
	svc.url = srv.URL

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	later := at.Add(time.Hour)
	svc.now = func() time.Time { return later }

	forbidden, _ := newUpdateCheckServer(t, http.StatusForbidden, nil)
	svc.url = forbidden.URL

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = true, want false")
	}
	if got, want := state.LastCheck.Error, UpdateCheckHTTPError; got != want {
		t.Fatalf("LastCheck.Error = %q, want %q", got, want)
	}
	if got, want := state.LastCheck.Status, http.StatusForbidden; got != want {
		t.Fatalf("LastCheck.Status = %d, want %d", got, want)
	}
	if !state.LastCheck.At.Equal(later) {
		t.Fatalf("LastCheck.At = %v, want %v", state.LastCheck.At, later)
	}
	if state.LastSuccessAt == nil {
		t.Fatalf("LastSuccessAt is nil, want the time of the first round")
	}
	if !state.LastSuccessAt.Equal(at) {
		t.Fatalf("LastSuccessAt = %v, want %v", state.LastSuccessAt, at)
	}
	if got, want := state.Available, "0.11.3"; got != want {
		t.Fatalf("Available = %q, want %q", got, want)
	}
	if got, want := state.Target, "0.11.3"; got != want {
		t.Fatalf("Target = %q, want %q", got, want)
	}

	found := false
	for _, line := range log.snapshot() {
		if strings.Contains(line, "403") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("the logged lines %v hold no 403", log.snapshot())
	}
}

func TestUpdateCheckRunRoundFailedRounds(t *testing.T) {
	t.Run("unreachable", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := srv.URL
		srv.Close()

		svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
		svc.url = url

		if err := svc.RunRound(context.Background()); err != nil {
			t.Fatalf("RunRound: %v", err)
		}

		state := svc.State()
		if state.LastCheck == nil {
			t.Fatalf("LastCheck is nil, want a round")
		}
		if got, want := state.LastCheck.Error, UpdateCheckUnreachable; got != want {
			t.Fatalf("LastCheck.Error = %q, want %q", got, want)
		}
	})

	t.Run("too large", func(t *testing.T) {
		body := latestReleaseBody(MaxLatestReleaseBytes + 1)
		srv, _ := newUpdateCheckServer(t, http.StatusOK, body)

		svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
		svc.url = srv.URL

		if err := svc.RunRound(context.Background()); err != nil {
			t.Fatalf("RunRound: %v", err)
		}

		state := svc.State()
		if state.LastCheck == nil {
			t.Fatalf("LastCheck is nil, want a round")
		}
		if got, want := state.LastCheck.Error, UpdateCheckTooLarge; got != want {
			t.Fatalf("LastCheck.Error = %q, want %q", got, want)
		}
	})

	t.Run("invalid response", func(t *testing.T) {
		srv, _ := newUpdateCheckServer(t, http.StatusOK, []byte("not json"))

		svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
		svc.url = srv.URL

		if err := svc.RunRound(context.Background()); err != nil {
			t.Fatalf("RunRound: %v", err)
		}

		state := svc.State()
		if state.LastCheck == nil {
			t.Fatalf("LastCheck is nil, want a round")
		}
		if got, want := state.LastCheck.Error, UpdateCheckInvalidResponse; got != want {
			t.Fatalf("LastCheck.Error = %q, want %q", got, want)
		}
	})
}

func TestUpdateCheckRunRoundOfADevelopmentBuild(t *testing.T) {
	srv, requests := newUpdateCheckServer(t, http.StatusOK, []byte(`{"tag_name":"v0.11.3"}`))

	svc, _, _ := newUpdateCheckTestService(t, "dev")
	svc.url = srv.URL

	if err := svc.RunRound(context.Background()); err == nil {
		t.Fatalf("RunRound returned nil, want an error")
	}

	if got := requests.Load(); got != 0 {
		t.Fatalf("the server got %d requests, want none", got)
	}
}

func TestUpdateCheckStateOnAnEmptyDatabase(t *testing.T) {
	svc, _, _ := newUpdateCheckTestService(t, "0.11.2")

	if got := svc.State(); got != (UpdateCheckState{}) {
		t.Fatalf("State() = %+v, want the zero state", got)
	}
}

func TestUpdateCheckRunRoundFailingSince(t *testing.T) {
	svc, _, _ := newUpdateCheckTestService(t, "0.11.2")

	t1 := time.Date(2024, time.May, 17, 10, 30, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	t3 := t2.Add(time.Hour)

	failing, _ := newUpdateCheckServer(t, http.StatusInternalServerError, nil)
	svc.url = failing.URL

	svc.now = func() time.Time { return t1 }
	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	state := svc.State()
	if state.FailingSince == nil {
		t.Fatalf("FailingSince is nil, want %v", t1)
	}
	if !state.FailingSince.Equal(t1) {
		t.Fatalf("FailingSince = %v, want %v", state.FailingSince, t1)
	}

	svc.now = func() time.Time { return t2 }
	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	state = svc.State()
	if state.FailingSince == nil {
		t.Fatalf("FailingSince is nil, want %v", t1)
	}
	if !state.FailingSince.Equal(t1) {
		t.Fatalf("FailingSince = %v, want %v", state.FailingSince, t1)
	}

	ok, _ := newUpdateCheckServer(t, http.StatusOK, []byte(`{"tag_name":"v0.11.2"}`))
	svc.url = ok.URL

	svc.now = func() time.Time { return t3 }
	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	state = svc.State()
	if state.FailingSince != nil {
		t.Fatalf("FailingSince = %v, want nil", state.FailingSince)
	}
}
