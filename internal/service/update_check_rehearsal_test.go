package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// checkBinary returns a check binary whose script is body: "#!/bin/sh\n"
// followed by body.
func checkBinary(body string) []byte {
	return []byte("#!/bin/sh\n" + body)
}

// writeRolledBackFile writes the record of a rolled back update in dir.
func writeRolledBackFile(t *testing.T, dir string, record map[string]any) {
	t.Helper()

	data, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("marshal the record: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, UpdateRolledBackFile), data, 0o644); err != nil {
		t.Fatalf("write %s: %v", UpdateRolledBackFile, err)
	}
}

// themeFailingReport is the report of a check that failed for a theme.
func themeFailingReport(t *testing.T) map[string]any {
	t.Helper()

	return map[string]any{
		"version": "0.11.3",
		"passed":  false,
		"failures": []any{
			map[string]any{"kind": "theme", "theme": "umono/folio/0.1.0", "rule": "rule a"},
		},
	}
}

// themeFailingBinary returns a check binary that writes a report that names
// a failing theme and exits with 1.
func themeFailingBinary(t *testing.T) []byte {
	t.Helper()

	report, err := json.Marshal(themeFailingReport(t))
	if err != nil {
		t.Fatalf("marshal the report: %v", err)
	}

	return checkBinary("printf '%s\\n' '" + string(report) + "'\nexit 1\n")
}

// checkBlocked compares the blocked update with want, field by field.
func checkBlocked(t *testing.T, blocked *UpdateBlocked, want *UpdateBlocked) {
	t.Helper()

	if blocked == nil {
		t.Fatalf("Blocked is nil, want %+v", want)
	}

	if blocked.Version != want.Version {
		t.Fatalf("Blocked.Version = %q, want %q", blocked.Version, want.Version)
	}
	if blocked.Stage != want.Stage {
		t.Fatalf("Blocked.Stage = %q, want %q", blocked.Stage, want.Stage)
	}
	if blocked.Reason != want.Reason {
		t.Fatalf("Blocked.Reason = %q, want %q", blocked.Reason, want.Reason)
	}
	if blocked.Detail != want.Detail {
		t.Fatalf("Blocked.Detail = %q, want %q", blocked.Detail, want.Detail)
	}
}

func TestRoundRehearsesTheRelease(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	body := `[ "$1" = check ] || exit 9` + "\n" +
		`pwd > ran-in` + "\n" +
		strings.TrimPrefix(string(passingCheckBinary()), "#!/bin/sh\n")

	rs.setBinary(t, checkBinary(body))

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}
	if state.Blocked != nil {
		t.Fatalf("Blocked = %+v, want nil", state.Blocked)
	}

	// The check ran in the project directory.
	if _, err := os.Stat(filepath.Join(svc.projectDir, "ran-in")); err != nil {
		t.Fatalf("the check did not run in the project directory: %v", err)
	}
}

func TestRoundBlocksAReleaseWhoseThemeFails(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	rs.setBinary(t, themeFailingBinary(t))

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}
	if got, want := state.UnverifiedRelease, ""; got != want {
		t.Fatalf("UnverifiedRelease = %q, want %q", got, want)
	}

	checkBlocked(t, state.Blocked, &UpdateBlocked{
		Version: "0.11.3",
		Stage:   "check",
		Reason:  "theme",
		Detail:  "umono/folio/0.1.0: rule a",
	})

	// The release passes the rehearsal after the theme is fixed.
	rs.setBinary(t, passingCheckBinary())

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state = svc.State()
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}
	if state.Blocked != nil {
		t.Fatalf("Blocked = %+v, want nil", state.Blocked)
	}
}

func TestRoundBlocksAReleaseWithoutAReport(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	rs.setBinary(t, checkBinary("echo \"panic: boom\" >&2\nexit 2\n"))

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}

	if state.Blocked == nil {
		t.Fatal("Blocked is nil, want a blocked update")
	}
	if got, want := state.Blocked.Stage, UpdateStageCheck; got != want {
		t.Fatalf("Blocked.Stage = %q, want %q", got, want)
	}
	if got, want := state.Blocked.Reason, UpdateReasonCheckError; got != want {
		t.Fatalf("Blocked.Reason = %q, want %q", got, want)
	}
	if !strings.Contains(state.Blocked.Detail, "panic: boom") {
		t.Fatalf("Blocked.Detail = %q, want it to hold the panic", state.Blocked.Detail)
	}
}

func TestRoundBlocksAReleaseWhoseCheckTimesOut(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)
	svc.rehearsalTimeout = 300 * time.Millisecond

	rs.setBinary(t, checkBinary("exec sleep 30\n"))

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}

	if state.Blocked == nil {
		t.Fatal("Blocked is nil, want a blocked update")
	}
	if got, want := state.Blocked.Stage, UpdateStageCheck; got != want {
		t.Fatalf("Blocked.Stage = %q, want %q", got, want)
	}
	if got, want := state.Blocked.Reason, UpdateReasonCheckTimeout; got != want {
		t.Fatalf("Blocked.Reason = %q, want %q", got, want)
	}
}

func TestRoundKeepsTheBlockedUpdateOnAnError(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	rs.setBinary(t, themeFailingBinary(t))

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	state := svc.State()
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}
	checkBlocked(t, state.Blocked, &UpdateBlocked{
		Version: "0.11.3",
		Stage:   "check",
		Reason:  "theme",
		Detail:  "umono/folio/0.1.0: rule a",
	})

	// The next round fails with an error of the server.
	rs.setStatus(rs.archiveName, 500)

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	state = svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = true, want false")
	}
	if got, want := state.LastCheck.Error, UpdateCheckHTTPError; got != want {
		t.Fatalf("LastCheck.Error = %q, want %q", got, want)
	}

	checkBlocked(t, state.Blocked, &UpdateBlocked{
		Version: "0.11.3",
		Stage:   "check",
		Reason:  "theme",
		Detail:  "umono/folio/0.1.0: rule a",
	})
}

func TestRoundClearsTheBlockedUpdateWithoutATarget(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	rs.setBinary(t, themeFailingBinary(t))

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	state := svc.State()
	if state.Blocked == nil {
		t.Fatal("Blocked is nil, want a blocked update")
	}

	// The patches are not applied any more, so the release is no target.
	settings := DefaultUpdateSettings()
	settings.AutoApplyPatches = false
	if err := svc.options.SaveUpdateSettings(settings); err != nil {
		t.Fatalf("SaveUpdateSettings: %v", err)
	}

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state = svc.State()
	if got, want := state.Target, ""; got != want {
		t.Fatalf("Target = %q, want %q", got, want)
	}
	if state.Blocked != nil {
		t.Fatalf("Blocked = %+v, want nil", state.Blocked)
	}
}

func TestRoundDoesNotRetryARolledBackRelease(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	writeRolledBackFile(t, svc.projectDir, map[string]any{
		"version": "0.11.3",
		"reason":  "migration",
		"detail":  "v0.11.3/0-x: boom",
	})

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}

	checkBlocked(t, state.Blocked, &UpdateBlocked{
		Version: "0.11.3",
		Stage:   "rollback",
		Reason:  "migration",
		Detail:  "v0.11.3/0-x: boom",
	})

	if got, want := rs.count("checksums.txt"), 0; got != want {
		t.Fatalf("checksums.txt got %d requests, want %d", got, want)
	}
	if got, want := rs.count("checksums.txt.minisig"), 0; got != want {
		t.Fatalf("checksums.txt.minisig got %d requests, want %d", got, want)
	}
	if got, want := rs.count(rs.archiveName), 0; got != want {
		t.Fatalf("the archive got %d requests, want %d", got, want)
	}
}

func TestRoundDoesNotRetryAReleaseOlderThanTheRolledBackOne(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	writeRolledBackFile(t, svc.projectDir, map[string]any{
		"version": "0.11.4",
		"reason":  "migration",
		"detail":  "v0.11.4/0-x: boom",
	})

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}

	if state.Blocked == nil {
		t.Fatal("Blocked is nil, want a blocked update")
	}
	if got, want := state.Blocked.Stage, UpdateStageRollback; got != want {
		t.Fatalf("Blocked.Stage = %q, want %q", got, want)
	}
	if got, want := rs.count(rs.archiveName), 0; got != want {
		t.Fatalf("the archive got %d requests, want %d", got, want)
	}
}

func TestRoundTriesAReleaseNewerThanTheRolledBackOne(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	writeRolledBackFile(t, svc.projectDir, map[string]any{
		"version": "0.11.2",
		"reason":  "migration",
		"detail":  "v0.11.2/0-x: boom",
	})

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}
	if state.Blocked != nil {
		t.Fatalf("Blocked = %+v, want nil", state.Blocked)
	}
	if got, want := rs.count(rs.archiveName), 1; got != want {
		t.Fatalf("the archive got %d requests, want %d", got, want)
	}
}

func TestRoundFailsOnAnUnreadableRolledBackRecord(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	path := filepath.Join(svc.projectDir, UpdateRolledBackFile)
	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatalf("write %s: %v", UpdateRolledBackFile, err)
	}

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = true, want false")
	}
	if got, want := state.LastCheck.Error, UpdateCheckLocalError; got != want {
		t.Fatalf("LastCheck.Error = %q, want %q", got, want)
	}
	if got, want := rs.count(rs.archiveName), 0; got != want {
		t.Fatalf("the archive got %d requests, want %d", got, want)
	}
}
