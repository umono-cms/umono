package service

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/umono-cms/trust"
	"github.com/umono-cms/umono/internal/models"
	"github.com/umono-cms/umono/internal/repository"
)

// newUpdateStatusTestService returns a status service with a database of its
// own, a project directory of its own and a fixed clock.
func newUpdateStatusTestService(t *testing.T, version string, devMode bool) (*UpdateStatusService, *UpdateCheckService, time.Time) {
	t.Helper()

	db := newUpdateCheckTestDB(t)
	if err := db.AutoMigrate(&models.AppliedUpdate{}); err != nil {
		t.Fatalf("migrate applied updates: %v", err)
	}

	repo := repository.NewOptionRepository(db)
	options := NewOptionService(repo, nil)
	checks := NewUpdateCheckService(repo, options, version, devMode, LatestReleaseURL, trust.Release())

	status := NewUpdateStatusService(checks, options, repository.NewAppliedUpdateRepository(db), version, devMode)
	status.projectDir = t.TempDir()

	now := time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC)
	status.now = func() time.Time { return now }

	return status, checks, now
}

// saveUpdateCheckState stores the state of the update checks.
func saveUpdateCheckState(t *testing.T, checks *UpdateCheckService, state UpdateCheckState) {
	t.Helper()

	data, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("marshal the state: %v", err)
	}
	if err := checks.repo.SaveOption(UpdateCheckStateOptionKey, string(data)); err != nil {
		t.Fatalf("save the state: %v", err)
	}
}

// mustStatus returns the status of the updates.
func mustStatus(t *testing.T, s *UpdateStatusService) UpdateStatus {
	t.Helper()

	status, err := s.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}

	return status
}

// TestUpdateStatusRestartPending: the status holds the update that waits for
// a restart and asks for the attention of the admin.
func TestUpdateStatusRestartPending(t *testing.T) {
	status, _, _ := newUpdateStatusTestService(t, "0.11.2", false)

	got := mustStatus(t, status)
	if got.RestartPending != nil {
		t.Errorf("RestartPending = %+v, want nil", got.RestartPending)
	}
	if got.Attention {
		t.Error("Attention = true, want false")
	}
	if got.Reasons == nil {
		t.Fatal("Reasons is nil, want an empty slice")
	}
	if !reflect.DeepEqual(got.Reasons, []string{}) {
		t.Errorf("Reasons = %v, want []", got.Reasons)
	}

	writePendingMarker(t, status.projectDir, `{"version":"0.11.3"}`)

	got = mustStatus(t, status)
	if got.RestartPending == nil {
		t.Fatal("RestartPending is nil, want the update that waits for a restart")
	}
	if got.RestartPending.Version != "0.11.3" {
		t.Errorf("RestartPending.Version = %q, want %q", got.RestartPending.Version, "0.11.3")
	}
	if got.Reasons == nil {
		t.Fatal("Reasons is nil, want the reasons of the status")
	}
	if !reflect.DeepEqual(got.Reasons, []string{UpdateAttentionRestartPending}) {
		t.Errorf("Reasons = %v, want %v", got.Reasons, []string{UpdateAttentionRestartPending})
	}
	if !got.Attention {
		t.Error("Attention = false, want true")
	}
	if got.Installed != "0.11.2" {
		t.Errorf("Installed = %q, want %q", got.Installed, "0.11.2")
	}
}

// TestUpdateStatusUnreadableMarker: a marker that cannot be read is shown as
// a restart that waits without a version.
func TestUpdateStatusUnreadableMarker(t *testing.T) {
	status, _, _ := newUpdateStatusTestService(t, "0.11.2", false)

	writePendingMarker(t, status.projectDir, `{`)

	got := mustStatus(t, status)
	if got.RestartPending == nil {
		t.Fatal("RestartPending is nil, want the update that waits for a restart")
	}
	if got.RestartPending.Version != "" {
		t.Errorf("RestartPending.Version = %q, want %q", got.RestartPending.Version, "")
	}
	if got.Reasons == nil {
		t.Fatal("Reasons is nil, want the reasons of the status")
	}
	if !reflect.DeepEqual(got.Reasons, []string{UpdateAttentionRestartPending}) {
		t.Errorf("Reasons = %v, want %v", got.Reasons, []string{UpdateAttentionRestartPending})
	}
}

// TestUpdateStatusAnotherMajor: a release of another major never makes the
// minor of the site unsupported.
func TestUpdateStatusAnotherMajor(t *testing.T) {
	status, checks, _ := newUpdateStatusTestService(t, "0.14.2", false)

	settings := DefaultUpdateSettings()
	settings.AutoApplyMinors = true
	if err := checks.options.SaveUpdateSettings(settings); err != nil {
		t.Fatalf("SaveUpdateSettings: %v", err)
	}

	saveUpdateCheckState(t, checks, UpdateCheckState{
		Available: "1.0.0",
		LastCheck: &UpdateCheckRound{OK: true},
	})

	got := mustStatus(t, status)
	if got.Available != "1.0.0" {
		t.Errorf("Available = %q, want %q", got.Available, "1.0.0")
	}
	if !got.MinorSupported {
		t.Error("MinorSupported = false, want true")
	}
	if got.PatchAvailable != "" {
		t.Errorf("PatchAvailable = %q, want %q", got.PatchAvailable, "")
	}
	if got.Attention {
		t.Error("Attention = true, want false")
	}
	if got.Reasons == nil {
		t.Fatal("Reasons is nil, want an empty slice")
	}
	if !reflect.DeepEqual(got.Reasons, []string{}) {
		t.Errorf("Reasons = %v, want []", got.Reasons)
	}
}

// TestUpdateStatusDevelopmentBuild: a development build never checks for
// updates and never asks for the attention of the admin.
func TestUpdateStatusDevelopmentBuild(t *testing.T) {
	status, checks, _ := newUpdateStatusTestService(t, "dev", false)

	saveUpdateCheckState(t, checks, UpdateCheckState{
		Available:         "0.12.0",
		Blocked:           &UpdateBlocked{Version: "0.12.0", Stage: UpdateStageCheck, Reason: "theme", Detail: "d"},
		UnverifiedRelease: "0.12.0",
	})
	writePendingMarker(t, status.projectDir, `{"version":"0.12.0"}`)

	got := mustStatus(t, status)
	if got.Installed != DevelopmentBuildVersion {
		t.Errorf("Installed = %q, want %q", got.Installed, DevelopmentBuildVersion)
	}
	if !got.DevelopmentBuild {
		t.Error("DevelopmentBuild = false, want true")
	}
	if got.ChecksEnabled {
		t.Error("ChecksEnabled = true, want false")
	}
	if got.Attention {
		t.Error("Attention = true, want false")
	}
	if got.Reasons == nil {
		t.Fatal("Reasons is nil, want an empty slice")
	}
	if !reflect.DeepEqual(got.Reasons, []string{}) {
		t.Errorf("Reasons = %v, want []", got.Reasons)
	}
}

// TestUpdateStatusDevMode: the theme dev mode never checks for updates and
// never asks for the attention of the admin.
func TestUpdateStatusDevMode(t *testing.T) {
	status, checks, _ := newUpdateStatusTestService(t, "0.11.2", true)

	saveUpdateCheckState(t, checks, UpdateCheckState{
		Available:         "0.12.0",
		Blocked:           &UpdateBlocked{Version: "0.12.0", Stage: UpdateStageCheck, Reason: "theme", Detail: "d"},
		UnverifiedRelease: "0.12.0",
	})
	writePendingMarker(t, status.projectDir, `{"version":"0.12.0"}`)

	got := mustStatus(t, status)
	if got.Installed != "0.11.2" {
		t.Errorf("Installed = %q, want %q", got.Installed, "0.11.2")
	}
	if !got.DevMode {
		t.Error("DevMode = false, want true")
	}
	if got.ChecksEnabled {
		t.Error("ChecksEnabled = true, want false")
	}
	if got.Attention {
		t.Error("Attention = true, want false")
	}
	if got.Reasons == nil {
		t.Fatal("Reasons is nil, want an empty slice")
	}
	if !reflect.DeepEqual(got.Reasons, []string{}) {
		t.Errorf("Reasons = %v, want []", got.Reasons)
	}
}

// TestUpdateStatusReasons: every state of the update checks gives the reasons
// that make the status ask for the attention of the admin.
func TestUpdateStatusReasons(t *testing.T) {
	now := time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC)

	cases := []struct {
		name     string
		settings func(*UpdateSettings)
		state    func(now time.Time) UpdateCheckState
		marker   bool
		want     []string
	}{
		{
			name:     "nothing",
			settings: nil,
			state: func(now time.Time) UpdateCheckState {
				return UpdateCheckState{
					LastCheck: &UpdateCheckRound{At: now, Host: "api.github.com", OK: true},
					Available: "0.11.2",
				}
			},
			want: []string{},
		},
		{
			name:     "blocked",
			settings: nil,
			state: func(now time.Time) UpdateCheckState {
				return UpdateCheckState{
					Blocked: &UpdateBlocked{Version: "0.11.3", Stage: UpdateStageCheck, Reason: "theme", Detail: "d"},
				}
			},
			want: []string{"blocked"},
		},
		{
			name:     "rollback blocked",
			settings: nil,
			state: func(now time.Time) UpdateCheckState {
				return UpdateCheckState{
					Blocked: &UpdateBlocked{Version: "0.11.3", Stage: UpdateStageRollback, Reason: "migration"},
				}
			},
			want: []string{"blocked"},
		},
		{
			name:     "minor unsupported",
			settings: nil,
			state: func(now time.Time) UpdateCheckState {
				return UpdateCheckState{
					Available: "0.12.0",
				}
			},
			want: []string{"minor_unsupported"},
		},
		{
			name:     "check failing",
			settings: nil,
			state: func(now time.Time) UpdateCheckState {
				lastSuccess := now.Add(-49 * time.Hour)

				return UpdateCheckState{
					LastCheck:     &UpdateCheckRound{At: now, Host: "api.github.com", OK: false, Error: UpdateCheckUnreachable},
					LastSuccessAt: &lastSuccess,
				}
			},
			want: []string{"check_failing"},
		},
		{
			name:     "check failing within 48 hours",
			settings: nil,
			state: func(now time.Time) UpdateCheckState {
				lastSuccess := now.Add(-47 * time.Hour)

				return UpdateCheckState{
					LastCheck:     &UpdateCheckRound{At: now, Host: "api.github.com", OK: false, Error: UpdateCheckUnreachable},
					LastSuccessAt: &lastSuccess,
				}
			},
			want: []string{},
		},
		{
			name:     "check never succeeded",
			settings: nil,
			state: func(now time.Time) UpdateCheckState {
				failingSince := now.Add(-49 * time.Hour)

				return UpdateCheckState{
					LastCheck:    &UpdateCheckRound{At: now, Host: "api.github.com", OK: false, Error: UpdateCheckUnreachable},
					FailingSince: &failingSince,
				}
			},
			want: []string{"check_failing"},
		},
		{
			name: "check failing while the checks are off",
			settings: func(s *UpdateSettings) {
				s.ChecksEnabled = false
			},
			state: func(now time.Time) UpdateCheckState {
				lastSuccess := now.Add(-49 * time.Hour)

				return UpdateCheckState{
					LastCheck:     &UpdateCheckRound{At: now, Host: "api.github.com", OK: false, Error: UpdateCheckUnreachable},
					LastSuccessAt: &lastSuccess,
				}
			},
			want: []string{},
		},
		{
			name:     "unverified release",
			settings: nil,
			state: func(now time.Time) UpdateCheckState {
				return UpdateCheckState{
					UnverifiedRelease: "0.11.3",
				}
			},
			want: []string{"unverified_release"},
		},
		{
			name: "patch available",
			settings: func(s *UpdateSettings) {
				s.AutoApplyPatches = false
			},
			state: func(now time.Time) UpdateCheckState {
				return UpdateCheckState{
					Available: "0.11.3",
				}
			},
			want: []string{"patch_available"},
		},
		{
			name:     "patch with the patch setting on",
			settings: nil,
			state: func(now time.Time) UpdateCheckState {
				return UpdateCheckState{
					Available: "0.11.3",
				}
			},
			want: []string{},
		},
		{
			name: "patch while the checks are off",
			settings: func(s *UpdateSettings) {
				s.ChecksEnabled = false
				s.AutoApplyPatches = false
			},
			state: func(now time.Time) UpdateCheckState {
				return UpdateCheckState{
					Available: "0.11.3",
				}
			},
			want: []string{},
		},
		{
			name:     "restart pending",
			settings: nil,
			state: func(now time.Time) UpdateCheckState {
				return UpdateCheckState{}
			},
			marker: true,
			want:   []string{"restart_pending"},
		},
		{
			name: "every reason",
			settings: func(s *UpdateSettings) {
				s.AutoApplyPatches = false
			},
			state: func(now time.Time) UpdateCheckState {
				lastSuccess := now.Add(-49 * time.Hour)

				return UpdateCheckState{
					Blocked:           &UpdateBlocked{Version: "0.11.3", Stage: UpdateStageCheck, Reason: "theme", Detail: "d"},
					LastCheck:         &UpdateCheckRound{At: now, Host: "api.github.com", OK: false, Error: UpdateCheckUnreachable},
					LastSuccessAt:     &lastSuccess,
					UnverifiedRelease: "0.12.0",
					Available:         "0.12.0",
				}
			},
			marker: true,
			want:   []string{"blocked", "minor_unsupported", "check_failing", "unverified_release", "restart_pending"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, checks, _ := newUpdateStatusTestService(t, "0.11.2", false)

			settings := DefaultUpdateSettings()
			if tc.settings != nil {
				tc.settings(&settings)
			}
			if err := checks.options.SaveUpdateSettings(settings); err != nil {
				t.Fatalf("SaveUpdateSettings: %v", err)
			}

			saveUpdateCheckState(t, checks, tc.state(now))

			if tc.marker {
				writePendingMarker(t, status.projectDir, `{"version":"0.11.3"}`)
			}

			got := mustStatus(t, status)

			if got.Reasons == nil {
				t.Fatal("Reasons is nil, want the reasons of the status")
			}
			if !reflect.DeepEqual(got.Reasons, tc.want) {
				t.Errorf("Reasons = %v, want %v", got.Reasons, tc.want)
			}
			if want := len(tc.want) > 0; got.Attention != want {
				t.Errorf("Attention = %t, want %t", got.Attention, want)
			}
		})
	}
}

// TestUpdateStatusOfAnInstalledRelease: a blocked update and an unverified
// release are shown only while the installed version is older, also when the
// update checks are off. The stored state does not change.
func TestUpdateStatusOfAnInstalledRelease(t *testing.T) {
	both := []string{UpdateAttentionBlocked, UpdateAttentionUnverifiedRelease}

	for _, tc := range []struct {
		installed string
		want      []string
	}{
		{installed: "0.11.2", want: both},
		{installed: "0.10.9", want: both},
		{installed: "0.11.3", want: []string{}},
		{installed: "v0.11.3", want: []string{}},
		{installed: "0.11.10", want: []string{}},
		{installed: "0.12.0", want: []string{}},
		{installed: "1.0.0", want: []string{}},
	} {
		t.Run(tc.installed, func(t *testing.T) {
			status, checks, _ := newUpdateStatusTestService(t, tc.installed, false)

			settings := DefaultUpdateSettings()
			settings.ChecksEnabled = false
			if err := checks.options.SaveUpdateSettings(settings); err != nil {
				t.Fatalf("SaveUpdateSettings: %v", err)
			}

			blocked := UpdateBlocked{Version: "0.11.3", Stage: UpdateStageCheck, Reason: "theme", Detail: "d"}
			state := UpdateCheckState{Blocked: &blocked, UnverifiedRelease: "0.11.3"}
			saveUpdateCheckState(t, checks, state)

			got := mustStatus(t, status)

			if !reflect.DeepEqual(got.Reasons, tc.want) {
				t.Errorf("Reasons = %v, want %v", got.Reasons, tc.want)
			}
			if want := len(tc.want) > 0; got.Attention != want {
				t.Errorf("Attention = %t, want %t", got.Attention, want)
			}

			if len(tc.want) > 0 {
				if got.Blocked == nil || *got.Blocked != blocked {
					t.Errorf("Blocked = %+v, want %+v", got.Blocked, blocked)
				}
				if got.UnverifiedRelease != "0.11.3" {
					t.Errorf("UnverifiedRelease = %q, want %q", got.UnverifiedRelease, "0.11.3")
				}
			} else {
				if got.Blocked != nil {
					t.Errorf("Blocked = %+v, want nil", got.Blocked)
				}
				if got.UnverifiedRelease != "" {
					t.Errorf("UnverifiedRelease = %q, want none", got.UnverifiedRelease)
				}
			}

			if stored := checks.State(); !reflect.DeepEqual(stored, state) {
				t.Errorf("the stored state is %+v, want %+v", stored, state)
			}
		})
	}
}

// TestUpdateStatusAfterARolledBackReleaseIsInstalled: the admin installs the
// release that was rolled back while the update checks are off. The warning
// stays until the new version runs, with umono upgrade and also when only the
// binary is replaced and nothing confirms the update.
func TestUpdateStatusAfterARolledBackReleaseIsInstalled(t *testing.T) {
	for _, tc := range []struct {
		name    string
		upgrade bool
		waiting []string
	}{
		{"umono upgrade", true, []string{UpdateAttentionBlocked, UpdateAttentionRestartPending}},
		{"another binary", false, []string{UpdateAttentionBlocked}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old, checks, _ := newUpdateStatusTestService(t, "0.11.2", false)
			dir := old.projectDir
			checks.projectDir = dir

			settings := DefaultUpdateSettings()
			settings.ChecksEnabled = false
			if err := checks.options.SaveUpdateSettings(settings); err != nil {
				t.Fatalf("SaveUpdateSettings: %v", err)
			}

			// The previous version starts after the rollback.
			if err := writeRolledBack(dir, rolledBackRecord{Version: "0.11.3", Reason: UpdateReasonCrash, Detail: "d"}); err != nil {
				t.Fatalf("writeRolledBack: %v", err)
			}
			if err := checks.RecordRolledBack(); err != nil {
				t.Fatalf("RecordRolledBack: %v", err)
			}

			// The release is on the disk, the previous version still runs.
			if tc.upgrade {
				writePendingMarker(t, dir, `{"version":"0.11.3"}`)
			}
			if got := mustStatus(t, old); !reflect.DeepEqual(got.Reasons, tc.waiting) {
				t.Errorf("Reasons before the restart = %v, want %v", got.Reasons, tc.waiting)
			}

			// The site starts again with the release, in the order of main.
			startup, err := BeginUpdateStartup(dir, "0.11.3", func(string) error { return nil })
			if err != nil {
				t.Fatalf("BeginUpdateStartup: %v", err)
			}
			checks = NewUpdateCheckService(checks.repo, checks.options, "0.11.3", false, LatestReleaseURL, trust.Release())
			checks.projectDir = dir
			if err := checks.RecordRolledBack(); err != nil {
				t.Fatalf("RecordRolledBack: %v", err)
			}
			if err := startup.Confirm(); err != nil {
				t.Fatalf("Confirm: %v", err)
			}

			status := NewUpdateStatusService(checks, checks.options, old.history, "0.11.3", false)
			status.projectDir = dir

			got := mustStatus(t, status)
			if got.Blocked != nil {
				t.Errorf("Blocked = %+v, want nil", got.Blocked)
			}
			if got.Attention {
				t.Errorf("Attention = true with %v, want false", got.Reasons)
			}
		})
	}
}

// TestUpdateStatusHistory: the history of the applied updates holds every
// applied update, the newest first.
func TestUpdateStatusHistory(t *testing.T) {
	status, _, _ := newUpdateStatusTestService(t, "0.11.3", false)

	got := mustStatus(t, status)
	if got.History == nil {
		t.Fatal("History is nil, want an empty slice")
	}
	if len(got.History) != 0 {
		t.Errorf("History = %v, want an empty slice", got.History)
	}

	t1 := time.Date(2026, time.November, 20, 9, 0, 0, 0, time.UTC)
	status.now = func() time.Time { return t1 }
	if err := status.RecordApplied("v0.11.2"); err != nil {
		t.Fatalf("RecordApplied: %v", err)
	}

	t2 := time.Date(2026, time.November, 27, 9, 0, 0, 0, time.UTC)
	status.now = func() time.Time { return t2 }
	if err := status.RecordApplied("0.11.3"); err != nil {
		t.Fatalf("RecordApplied: %v", err)
	}

	got = mustStatus(t, status)
	if len(got.History) != 2 {
		t.Fatalf("History = %v, want two entries", got.History)
	}

	if got.History[0].Version != "0.11.3" {
		t.Errorf("History[0].Version = %q, want %q", got.History[0].Version, "0.11.3")
	}
	if !got.History[0].At.Equal(t2) {
		t.Errorf("History[0].At = %v, want %v", got.History[0].At, t2)
	}
	if got.History[1].Version != "0.11.2" {
		t.Errorf("History[1].Version = %q, want %q", got.History[1].Version, "0.11.2")
	}
	if !got.History[1].At.Equal(t1) {
		t.Errorf("History[1].At = %v, want %v", got.History[1].At, t1)
	}
}

// TestUpdateStatusAppliedNotice: the status holds the notice of the latest
// applied update until the admin dismisses it, and the history of the applied
// updates stays.
func TestUpdateStatusAppliedNotice(t *testing.T) {
	status, _, _ := newUpdateStatusTestService(t, "0.11.3", false)

	got := mustStatus(t, status)
	if got.AppliedNotice != nil {
		t.Fatalf("AppliedNotice = %+v, want nil", got.AppliedNotice)
	}

	if err := status.RecordApplied("v0.11.2"); err != nil {
		t.Fatalf("RecordApplied: %v", err)
	}
	if err := status.RecordApplied("v0.11.3"); err != nil {
		t.Fatalf("RecordApplied: %v", err)
	}

	got = mustStatus(t, status)
	if got.AppliedNotice == nil {
		t.Fatal("AppliedNotice is nil, want the notice of the applied update")
	}
	if got.AppliedNotice.Version != "0.11.3" {
		t.Errorf("AppliedNotice.Version = %q, want %q", got.AppliedNotice.Version, "0.11.3")
	}

	if err := status.DismissAppliedNotice("v0.11.3"); err != nil {
		t.Fatalf("DismissAppliedNotice: %v", err)
	}

	got = mustStatus(t, status)
	if got.AppliedNotice != nil {
		t.Fatalf("AppliedNotice = %+v, want nil", got.AppliedNotice)
	}
	if len(got.History) != 2 {
		t.Fatalf("History = %v, want two entries", got.History)
	}

	if err := status.RecordApplied("0.11.4"); err != nil {
		t.Fatalf("RecordApplied: %v", err)
	}

	got = mustStatus(t, status)
	if got.AppliedNotice == nil {
		t.Fatal("AppliedNotice is nil, want the notice of the applied update")
	}
	if got.AppliedNotice.Version != "0.11.4" {
		t.Errorf("AppliedNotice.Version = %q, want %q", got.AppliedNotice.Version, "0.11.4")
	}
}
