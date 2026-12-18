package service

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// restartRecorder records the calls of the restart of a service: the binary
// it got and the state the service had stored at that moment.
type restartRecorder struct {
	binaries []string
	states   []UpdateCheckState
}

// recordRestarts sets a restart on svc that records its calls and returns
// err.
func recordRestarts(svc *UpdateCheckService, err error) *restartRecorder {
	r := &restartRecorder{}

	svc.SetRestart(func(binary string) error {
		r.binaries = append(r.binaries, binary)
		r.states = append(r.states, svc.State())

		return err
	})

	return r
}

// checkNotApplied fails unless the project directory still holds the old
// binary and umono.json, no umono.previous, and the restart was not called.
func checkNotApplied(t *testing.T, svc *UpdateCheckService, r *restartRecorder) {
	t.Helper()

	if got, want := readFile(t, filepath.Join(svc.projectDir, "umono")), "old binary"; got != want {
		t.Fatalf("the binary holds %q, want %q", got, want)
	}

	if got, want := readFile(t, filepath.Join(svc.projectDir, "umono.json")), "old json"; got != want {
		t.Fatalf("umono.json holds %q, want %q", got, want)
	}

	if _, err := os.Stat(filepath.Join(svc.projectDir, PreviousBinaryName)); !os.IsNotExist(err) {
		t.Fatalf("%s exists: %v", PreviousBinaryName, err)
	}

	if len(r.binaries) != 0 {
		t.Fatalf("the restart was called %d times, want none", len(r.binaries))
	}
}

// checkNoMarker fails when the project directory holds a marker of an
// update that is not confirmed yet.
func checkNoMarker(t *testing.T, svc *UpdateCheckService) {
	t.Helper()

	if _, err := os.Stat(filepath.Join(svc.projectDir, UpdatePendingFile)); !os.IsNotExist(err) {
		t.Fatalf("%s exists: %v", UpdatePendingFile, err)
	}
}

// runningCheckBinary returns a check binary that writes the file ran in the
// project directory and then passes the check.
func runningCheckBinary() []byte {
	return checkBinary("touch ran\n" + strings.TrimPrefix(string(passingCheckBinary()), "#!/bin/sh\n"))
}

func TestRoundAppliesTheRelease(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	r := recordRestarts(svc, nil)

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	if got, want := readFile(t, filepath.Join(svc.projectDir, "umono")), string(passingCheckBinary()); got != want {
		t.Fatalf("the binary holds %q, want %q", got, want)
	}

	if got, want := readFile(t, filepath.Join(svc.projectDir, "umono.json")), "{}"; got != want {
		t.Fatalf("umono.json holds %q, want %q", got, want)
	}

	if got, want := readFile(t, filepath.Join(svc.projectDir, PreviousBinaryName)), "old binary"; got != want {
		t.Fatalf("%s holds %q, want %q", PreviousBinaryName, got, want)
	}

	if got, want := readFile(t, filepath.Join(svc.projectDir, PreviousManifestName)), "old json"; got != want {
		t.Fatalf("%s holds %q, want %q", PreviousManifestName, got, want)
	}

	if got, want := readFile(t, filepath.Join(svc.projectDir, UpdatePendingFile)), `{"version":"0.11.3"}`; got != want {
		t.Fatalf("the marker holds %q, want %q", got, want)
	}

	if got, want := r.binaries, []string{filepath.Join(svc.projectDir, "umono")}; len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("the restarts got %q, want %q", got, want)
	}

	if len(r.states) != 1 {
		t.Fatalf("the restart recorded %d states, want one", len(r.states))
	}

	if r.states[0].LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}

	if !r.states[0].LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}

	if r.states[0].Blocked != nil {
		t.Fatalf("Blocked = %+v, want nil", r.states[0].Blocked)
	}

	unlock, err := lockUpdate(svc.projectDir)
	if err != nil {
		t.Fatalf("lockUpdate after the round: %v", err)
	}
	unlock()

	checkNoDownloadDir(t, svc)
}

func TestRoundWithoutRestartLeavesTheReleaseInPlace(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	if got, want := readFile(t, filepath.Join(svc.projectDir, "umono")), string(passingCheckBinary()); got != want {
		t.Fatalf("the binary holds %q, want %q", got, want)
	}

	if _, err := os.Stat(filepath.Join(svc.projectDir, UpdatePendingFile)); err != nil {
		t.Fatalf("the marker does not exist: %v", err)
	}
}

func TestRoundReturnsTheErrorOfRestart(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	recordRestarts(svc, errors.New("exec failed"))

	err := svc.RunRound(context.Background())
	if err == nil {
		t.Fatalf("RunRound returned nil, want an error")
	}

	if !strings.Contains(err.Error(), "exec failed") {
		t.Fatalf("the error is %q, want it to mention exec failed", err.Error())
	}

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}

	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}
}

func TestRoundDoesNotDownloadWithAPendingUpdate(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	r := recordRestarts(svc, nil)

	if err := writePending(svc.projectDir, "0.11.3"); err != nil {
		t.Fatalf("writePending: %v", err)
	}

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

	if got, want := rs.count("checksums.txt"), 0; got != want {
		t.Fatalf("checksums.txt got %d requests, want %d", got, want)
	}

	if got, want := rs.count("checksums.txt.minisig"), 0; got != want {
		t.Fatalf("checksums.txt.minisig got %d requests, want %d", got, want)
	}

	if got, want := rs.count(rs.archiveName), 0; got != want {
		t.Fatalf("the archive got %d requests, want %d", got, want)
	}

	if got, want := readFile(t, filepath.Join(svc.projectDir, "umono")), "old binary"; got != want {
		t.Fatalf("the binary holds %q, want %q", got, want)
	}

	if got, want := readFile(t, filepath.Join(svc.projectDir, UpdatePendingFile)), `{"version":"0.11.3"}`; got != want {
		t.Fatalf("the marker holds %q, want %q", got, want)
	}

	checkNotApplied(t, svc, r)
}

func TestRoundSeesAMarkerWrittenDuringTheDownload(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	r := recordRestarts(svc, nil)

	rs.setBinary(t, runningCheckBinary())

	rs.setHandler(rs.archiveName, func(w http.ResponseWriter, req *http.Request) {
		if err := writePending(svc.projectDir, "0.11.4"); err != nil {
			t.Errorf("writePending: %v", err)
		}

		rs.mu.Lock()
		archive := rs.archive
		rs.mu.Unlock()

		_, _ = w.Write(archive)
	})

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	if got, want := rs.count(rs.archiveName), 1; got != want {
		t.Fatalf("the archive got %d requests, want %d", got, want)
	}

	if _, err := os.Stat(filepath.Join(svc.projectDir, "ran")); !os.IsNotExist(err) {
		t.Fatalf("the check ran: %v", err)
	}

	if got, want := readFile(t, filepath.Join(svc.projectDir, "umono")), "old binary"; got != want {
		t.Fatalf("the binary holds %q, want %q", got, want)
	}

	if got, want := readFile(t, filepath.Join(svc.projectDir, UpdatePendingFile)), `{"version":"0.11.4"}`; got != want {
		t.Fatalf("the marker holds %q, want %q", got, want)
	}

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}

	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}

	checkNotApplied(t, svc, r)
}

func TestRoundSkipsWhileAnotherProcessHoldsTheLock(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	r := recordRestarts(svc, nil)

	rs.setBinary(t, runningCheckBinary())

	release := holdUpdateLock(t, svc.projectDir)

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

	if _, err := os.Stat(filepath.Join(svc.projectDir, "ran")); !os.IsNotExist(err) {
		t.Fatalf("the check ran: %v", err)
	}

	checkNotApplied(t, svc, r)

	checkNoMarker(t, svc)

	release()

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound after the lock was released: %v", err)
	}

	if got, want := len(r.binaries), 1; got != want {
		t.Fatalf("the restart was called %d times, want %d", got, want)
	}

	if _, err := os.Stat(filepath.Join(svc.projectDir, UpdatePendingFile)); err != nil {
		t.Fatalf("the marker does not exist: %v", err)
	}
}

func TestRoundRecordsALocalErrorWhenTheFilesCannotBeReplaced(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	r := recordRestarts(svc, nil)

	saved := renameFile
	t.Cleanup(func() {
		renameFile = saved
	})

	renameFile = func(old, new string) error {
		if new == filepath.Join(svc.projectDir, "umono.json") {
			return errors.New("no space")
		}

		return os.Rename(old, new)
	}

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

	if got, want := state.LastCheck.Error, UpdateCheckLocalError; got != want {
		t.Fatalf("LastCheck.Error = %q, want %q", got, want)
	}

	if !strings.Contains(state.LastCheck.Message, "no space") {
		t.Fatalf("LastCheck.Message = %q, want it to mention no space", state.LastCheck.Message)
	}

	checkNotApplied(t, svc, r)

	checkNoMarker(t, svc)

	checkNoDownloadDir(t, svc)
}

func TestRoundDoesNotApplyAReleaseWhoseThemeFails(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	r := recordRestarts(svc, nil)

	rs.setBinary(t, themeFailingBinary(t))

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	state := svc.State()
	if state.Blocked == nil {
		t.Fatalf("Blocked is nil, want a blocked update")
	}

	if got, want := state.Blocked.Reason, "theme"; got != want {
		t.Fatalf("Blocked.Reason = %q, want %q", got, want)
	}

	checkNotApplied(t, svc, r)

	checkNoMarker(t, svc)
}

func TestRoundDoesNotApplyAReleaseWhoseCheckFails(t *testing.T) {
	tests := []struct {
		name    string
		binary  []byte
		timeout time.Duration
		reason  string
	}{
		{
			name:   "dies without a report",
			binary: checkBinary("echo dying >&2\nkill -9 $$\n"),
			reason: UpdateReasonCheckError,
		},
		{
			name:   "exits with a code without a failure",
			binary: checkBinary(strings.TrimPrefix(string(passingCheckBinary()), "#!/bin/sh\n") + "exit 3\n"),
			reason: UpdateReasonCheckError,
		},
		{
			name:    "runs past its time limit",
			binary:  checkBinary("exec sleep 30\n"),
			timeout: 300 * time.Millisecond,
			reason:  UpdateReasonCheckTimeout,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

			svc := newReleaseDownloadService(t, rs, verifier)

			if tt.timeout != 0 {
				svc.rehearsalTimeout = tt.timeout
			}

			r := recordRestarts(svc, nil)

			rs.setBinary(t, tt.binary)

			if err := svc.RunRound(context.Background()); err != nil {
				t.Fatalf("RunRound: %v", err)
			}

			state := svc.State()
			if state.Blocked == nil {
				t.Fatalf("Blocked is nil, want a blocked update")
			}

			if got, want := state.Blocked.Stage, UpdateStageCheck; got != want {
				t.Fatalf("Blocked.Stage = %q, want %q", got, want)
			}

			if got, want := state.Blocked.Reason, tt.reason; got != want {
				t.Fatalf("Blocked.Reason = %q, want %q", got, want)
			}

			if state.LastCheck == nil {
				t.Fatalf("LastCheck is nil, want a round")
			}

			if !state.LastCheck.OK {
				t.Fatalf("LastCheck.OK = false, want true")
			}

			checkNotApplied(t, svc, r)

			checkNoMarker(t, svc)
		})
	}
}
