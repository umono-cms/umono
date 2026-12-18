package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestDue(t *testing.T) {
	settings := DefaultUpdateSettings()
	settings.CheckIntervalHours = 12

	last := time.Date(2024, time.May, 17, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		now      time.Time
		settings UpdateSettings
		state    UpdateCheckState
		want     bool
	}{
		{
			name:     "no round yet",
			now:      last,
			settings: settings,
			state:    UpdateCheckState{},
			want:     true,
		},
		{
			name:     "before the interval",
			now:      last.Add(11*time.Hour + 59*time.Minute),
			settings: settings,
			state:    UpdateCheckState{LastCheck: &UpdateCheckRound{At: last}},
			want:     false,
		},
		{
			name:     "the interval passed",
			now:      last.Add(12 * time.Hour),
			settings: settings,
			state:    UpdateCheckState{LastCheck: &UpdateCheckRound{At: last}},
			want:     true,
		},
		{
			name:     "after the interval",
			now:      last.Add(13 * time.Hour),
			settings: settings,
			state:    UpdateCheckState{LastCheck: &UpdateCheckRound{At: last}},
			want:     true,
		},
		{
			name:     "the clock went back",
			now:      last.Add(-time.Hour),
			settings: settings,
			state:    UpdateCheckState{LastCheck: &UpdateCheckRound{At: last}},
			want:     true,
		},
		{
			name: "the checks are off",
			now:  last,
			settings: UpdateSettings{
				ChecksEnabled:      false,
				CheckIntervalHours: 12,
			},
			state: UpdateCheckState{},
			want:  false,
		},
		{
			name: "a shorter interval",
			now:  last.Add(6 * time.Hour),
			settings: UpdateSettings{
				ChecksEnabled:      true,
				CheckIntervalHours: 6,
			},
			state: UpdateCheckState{LastCheck: &UpdateCheckRound{At: last}},
			want:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := due(tt.now, tt.settings, tt.state); got != tt.want {
				t.Fatalf("due(%v, %+v, %+v) = %v, want %v", tt.now, tt.settings, tt.state, got, tt.want)
			}
		})
	}
}

// newUpdateCheckStartServer returns a server that answers with
// {"tag_name":"v0.11.3"} for the first request and with 403 after it, and the
// number of requests it got.
func newUpdateCheckStartServer(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()

	requests := &atomic.Int64{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"tag_name":"v0.11.3"}`))
			return
		}

		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)

	return srv, requests
}

func TestStartOfADevelopmentBuild(t *testing.T) {
	srv, requests := newUpdateCheckStartServer(t)

	svc, log, _ := newUpdateCheckTestService(t, "dev")
	svc.url = srv.URL
	svc.tick = 10 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	svc.Start(ctx)

	time.Sleep(300 * time.Millisecond)

	if got := requests.Load(); got != 0 {
		t.Fatalf("the server got %d requests, want none", got)
	}

	lines := log.snapshot()
	if len(lines) != 1 || lines[0] != DevelopmentBuildUpdateLog {
		t.Fatalf("the logged lines are %v, want [%q]", lines, DevelopmentBuildUpdateLog)
	}

	cancel()
	time.Sleep(50 * time.Millisecond)
}

func TestStartInTheThemeDevMode(t *testing.T) {
	srv, requests := newUpdateCheckStartServer(t)

	svc, log, _ := newUpdateCheckTestService(t, "0.11.2")
	svc.url = srv.URL
	svc.devMode = true
	svc.tick = 10 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	svc.Start(ctx)

	time.Sleep(300 * time.Millisecond)

	if got := requests.Load(); got != 0 {
		t.Fatalf("the server got %d requests, want none", got)
	}

	lines := log.snapshot()
	if len(lines) != 1 || lines[0] != ThemeDevModeUpdateLog {
		t.Fatalf("the logged lines are %v, want [%q]", lines, ThemeDevModeUpdateLog)
	}

	cancel()
	time.Sleep(50 * time.Millisecond)
}

func TestStartRunsADueRound(t *testing.T) {
	srv, requests := newUpdateCheckStartServer(t)

	svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
	svc.url = srv.URL
	svc.tick = 10 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	svc.Start(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for requests.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	if got := requests.Load(); got != 1 {
		t.Fatalf("the server got %d requests, want one", got)
	}

	time.Sleep(200 * time.Millisecond)

	if got := requests.Load(); got != 1 {
		t.Fatalf("the server got %d requests, want one", got)
	}

	state := svc.State()
	if got, want := state.Available, "0.11.3"; got != want {
		t.Fatalf("Available = %q, want %q", got, want)
	}

	cancel()
	time.Sleep(50 * time.Millisecond)
}

func TestStartWithTheChecksDisabled(t *testing.T) {
	srv, requests := newUpdateCheckStartServer(t)

	svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
	svc.url = srv.URL
	svc.tick = 10 * time.Millisecond

	settings := DefaultUpdateSettings()
	settings.ChecksEnabled = false
	if err := svc.options.SaveUpdateSettings(settings); err != nil {
		t.Fatalf("SaveUpdateSettings: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	svc.Start(ctx)

	time.Sleep(300 * time.Millisecond)

	if got := requests.Load(); got != 0 {
		t.Fatalf("the server got %d requests, want none", got)
	}

	cancel()
	time.Sleep(50 * time.Millisecond)
}
