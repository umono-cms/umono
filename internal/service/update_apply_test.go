package service

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// holdUpdateLockEnv names the environment variable that tells the helper
// process which directory it has to lock.
const holdUpdateLockEnv = "UMONO_TEST_HOLD_UPDATE_LOCK"

// TestHelperHoldUpdateLock holds the update lock of the directory of the
// environment variable UMONO_TEST_HOLD_UPDATE_LOCK until it is killed. It
// does nothing when the variable is not set: the test binary runs it in
// every round, so it must be quiet then.
func TestHelperHoldUpdateLock(t *testing.T) {
	dir := os.Getenv(holdUpdateLockEnv)
	if dir == "" {
		t.Skip("the environment variable " + holdUpdateLockEnv + " is not set")
	}

	unlock, err := lockUpdate(dir)
	if err != nil {
		t.Fatalf("lockUpdate(%q): %v", dir, err)
	}
	defer unlock()

	if _, err := os.Stdout.WriteString("locked\n"); err != nil {
		t.Fatalf("write to stdout: %v", err)
	}

	select {}
}

// holdUpdateLock starts a process that holds the update lock of dir: the
// test binary running TestHelperHoldUpdateLock. It returns when the lock is
// held. The returned function kills the process and waits for it; it is
// also called at the cleanup of t.
func holdUpdateLock(t *testing.T, dir string) func() {
	t.Helper()

	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldUpdateLock$")
	cmd.Env = append(os.Environ(), holdUpdateLockEnv+"="+dir)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("the pipe of stdout: %v", err)
	}

	if err := cmd.Start(); err != nil {
		t.Fatalf("start the helper process: %v", err)
	}

	var once sync.Once

	stop := func() {
		once.Do(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}

			_ = cmd.Wait()
		})
	}

	t.Cleanup(stop)

	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		if scanner.Text() == "locked" {
			return stop
		}
	}

	t.Fatalf("the helper process ended before it held the lock of %s: %v", dir, scanner.Err())

	return stop
}

// writeProject writes the files of an installed project in dir: the umono
// binary and umono.json.
func writeProject(t *testing.T, dir, binary, manifest string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, "umono"), []byte(binary), 0o755); err != nil {
		t.Fatalf("write the binary: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "umono.json"), []byte(manifest), 0o644); err != nil {
		t.Fatalf("write umono.json: %v", err)
	}
}

// readFile returns the content of the file at path.
func readFile(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	return string(data)
}

func TestLockUpdate(t *testing.T) {
	dir := t.TempDir()

	unlock, err := lockUpdate(dir)
	if err != nil {
		t.Fatalf("lockUpdate: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, UpdateLockFile)); err != nil {
		t.Fatalf("stat %s: %v", UpdateLockFile, err)
	}

	unlock()

	unlock, err = lockUpdate(dir)
	if err != nil {
		t.Fatalf("lockUpdate after the unlock: %v", err)
	}
	unlock()
}

func TestLockUpdateHeldByAnotherProcess(t *testing.T) {
	dir := t.TempDir()

	stop := holdUpdateLock(t, dir)

	_, err := lockUpdate(dir)
	if err == nil {
		t.Fatalf("lockUpdate returned nil, want an error")
	}
	if !errors.Is(err, errUpdateLocked) {
		t.Fatalf("lockUpdate returned %v, want errUpdateLocked", err)
	}

	stop()

	unlock, err := lockUpdate(dir)
	if err != nil {
		t.Fatalf("lockUpdate after the process died: %v", err)
	}
	unlock()
}

func TestPendingExists(t *testing.T) {
	dir := t.TempDir()

	exists, err := pendingExists(dir)
	if err != nil {
		t.Fatalf("pendingExists: %v", err)
	}
	if exists {
		t.Fatalf("pendingExists = true, want false")
	}

	if err := writePending(dir, "0.11.3"); err != nil {
		t.Fatalf("writePending: %v", err)
	}

	exists, err = pendingExists(dir)
	if err != nil {
		t.Fatalf("pendingExists: %v", err)
	}
	if !exists {
		t.Fatalf("pendingExists = false, want true")
	}
}

func TestWritePending(t *testing.T) {
	dir := t.TempDir()

	if err := writePending(dir, "0.11.3"); err != nil {
		t.Fatalf("writePending: %v", err)
	}

	path := filepath.Join(dir, UpdatePendingFile)
	if got, want := readFile(t, path), `{"version":"0.11.3"}`; got != want {
		t.Fatalf("the marker holds %q, want %q", got, want)
	}

	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("the temporary file of the marker exists: %v", err)
	}
}

func TestApplyRelease(t *testing.T) {
	project := t.TempDir()
	release := t.TempDir()

	writeProject(t, project, "old binary", "old json")
	writeProject(t, release, "new binary", "new json")

	if err := applyRelease(project, release, "0.11.3"); err != nil {
		t.Fatalf("applyRelease: %v", err)
	}

	binary := filepath.Join(project, "umono")
	if got, want := readFile(t, binary), "new binary"; got != want {
		t.Fatalf("the binary holds %q, want %q", got, want)
	}

	info, err := os.Stat(binary)
	if err != nil {
		t.Fatalf("stat the binary: %v", err)
	}
	if got, want := info.Mode().Perm(), os.FileMode(0o755); got != want {
		t.Fatalf("the mode of the binary is %v, want %v", got, want)
	}

	if got, want := readFile(t, filepath.Join(project, "umono.json")), "new json"; got != want {
		t.Fatalf("umono.json holds %q, want %q", got, want)
	}

	if got, want := readFile(t, filepath.Join(project, PreviousBinaryName)), "old binary"; got != want {
		t.Fatalf("%s holds %q, want %q", PreviousBinaryName, got, want)
	}

	if got, want := readFile(t, filepath.Join(project, PreviousManifestName)), "old json"; got != want {
		t.Fatalf("%s holds %q, want %q", PreviousManifestName, got, want)
	}

	if got, want := readFile(t, filepath.Join(project, UpdatePendingFile)), `{"version":"0.11.3"}`; got != want {
		t.Fatalf("the marker holds %q, want %q", got, want)
	}

	if _, err := os.Stat(filepath.Join(release, "umono")); !os.IsNotExist(err) {
		t.Fatalf("the release still holds its binary: %v", err)
	}

	if _, err := os.Stat(filepath.Join(release, "umono.json")); !os.IsNotExist(err) {
		t.Fatalf("the release still holds its umono.json: %v", err)
	}

	if _, err := os.Stat(filepath.Join(project, PreviousBinaryName+".tmp")); !os.IsNotExist(err) {
		t.Fatalf("the temporary file of the binary exists: %v", err)
	}

	if _, err := os.Stat(filepath.Join(project, PreviousManifestName+".tmp")); !os.IsNotExist(err) {
		t.Fatalf("the temporary file of umono.json exists: %v", err)
	}
}

func TestApplyReleaseReplacesThePreviousFiles(t *testing.T) {
	project := t.TempDir()
	release := t.TempDir()

	writeProject(t, project, "old binary", "old json")
	writeProject(t, release, "new binary", "new json")

	if err := os.WriteFile(filepath.Join(project, PreviousBinaryName), []byte("older binary"), 0o755); err != nil {
		t.Fatalf("write %s: %v", PreviousBinaryName, err)
	}

	if err := os.WriteFile(filepath.Join(project, PreviousManifestName), []byte("older json"), 0o644); err != nil {
		t.Fatalf("write %s: %v", PreviousManifestName, err)
	}

	if err := applyRelease(project, release, "0.11.3"); err != nil {
		t.Fatalf("applyRelease: %v", err)
	}

	if got, want := readFile(t, filepath.Join(project, PreviousBinaryName)), "old binary"; got != want {
		t.Fatalf("%s holds %q, want %q", PreviousBinaryName, got, want)
	}

	if got, want := readFile(t, filepath.Join(project, PreviousManifestName)), "old json"; got != want {
		t.Fatalf("%s holds %q, want %q", PreviousManifestName, got, want)
	}
}

func TestApplyReleaseFailsWithoutTheBinaryOfTheRelease(t *testing.T) {
	project := t.TempDir()
	release := t.TempDir()

	writeProject(t, project, "old binary", "old json")

	if err := os.WriteFile(filepath.Join(release, "umono.json"), []byte("new json"), 0o644); err != nil {
		t.Fatalf("write the umono.json of the release: %v", err)
	}

	err := applyRelease(project, release, "0.11.3")
	if err == nil {
		t.Fatalf("applyRelease returned nil, want an error")
	}

	var checkErr *UpdateCheckError
	if !errors.As(err, &checkErr) {
		t.Fatalf("err = %v, want an *UpdateCheckError", err)
	}
	if got, want := checkErr.Kind, UpdateCheckLocalError; got != want {
		t.Fatalf("kind = %q, want %q", got, want)
	}

	if got, want := readFile(t, filepath.Join(project, "umono")), "old binary"; got != want {
		t.Fatalf("the binary holds %q, want %q", got, want)
	}

	if got, want := readFile(t, filepath.Join(project, "umono.json")), "old json"; got != want {
		t.Fatalf("umono.json holds %q, want %q", got, want)
	}

	if _, err := os.Stat(filepath.Join(project, UpdatePendingFile)); !os.IsNotExist(err) {
		t.Fatalf("the marker exists: %v", err)
	}
}

func TestApplyReleasePutsTheOldFilesBack(t *testing.T) {
	project := t.TempDir()
	release := t.TempDir()

	writeProject(t, project, "old binary", "old json")
	writeProject(t, release, "new binary", "new json")

	saved := renameFile
	t.Cleanup(func() {
		renameFile = saved
	})

	renameFile = func(old, new string) error {
		if new == filepath.Join(project, "umono.json") {
			return errors.New("no space")
		}

		return os.Rename(old, new)
	}

	err := applyRelease(project, release, "0.11.3")
	if err == nil {
		t.Fatalf("applyRelease returned nil, want an error")
	}

	var checkErr *UpdateCheckError
	if !errors.As(err, &checkErr) {
		t.Fatalf("err = %v, want an *UpdateCheckError", err)
	}
	if got, want := checkErr.Kind, UpdateCheckLocalError; got != want {
		t.Fatalf("kind = %q, want %q", got, want)
	}
	if !strings.Contains(checkErr.Message, "no space") {
		t.Fatalf("message = %q, want it to mention no space", checkErr.Message)
	}

	if got, want := readFile(t, filepath.Join(project, "umono")), "old binary"; got != want {
		t.Fatalf("the binary holds %q, want %q", got, want)
	}

	if got, want := readFile(t, filepath.Join(project, "umono.json")), "old json"; got != want {
		t.Fatalf("umono.json holds %q, want %q", got, want)
	}

	if _, err := os.Stat(filepath.Join(project, UpdatePendingFile)); !os.IsNotExist(err) {
		t.Fatalf("the marker exists: %v", err)
	}

	if got, want := readFile(t, filepath.Join(release, "umono.json")), "new json"; got != want {
		t.Fatalf("the umono.json of the release holds %q, want %q", got, want)
	}
}

func TestApplyReleaseWithoutTheMarker(t *testing.T) {
	project := t.TempDir()
	release := t.TempDir()

	writeProject(t, project, "old binary", "old json")
	writeProject(t, release, "new binary", "new json")

	saved := renameFile
	t.Cleanup(func() {
		renameFile = saved
	})

	renameFile = func(old, new string) error {
		if new == filepath.Join(project, UpdatePendingFile) {
			return errors.New("no space")
		}

		return os.Rename(old, new)
	}

	err := applyRelease(project, release, "0.11.3")
	if err == nil {
		t.Fatalf("applyRelease returned nil, want an error")
	}

	var checkErr *UpdateCheckError
	if !errors.As(err, &checkErr) {
		t.Fatalf("err = %v, want an *UpdateCheckError", err)
	}
	if got, want := checkErr.Kind, UpdateCheckLocalError; got != want {
		t.Fatalf("kind = %q, want %q", got, want)
	}

	if got, want := readFile(t, filepath.Join(project, "umono")), "old binary"; got != want {
		t.Fatalf("the binary holds %q, want %q", got, want)
	}

	if got, want := readFile(t, filepath.Join(project, "umono.json")), "old json"; got != want {
		t.Fatalf("umono.json holds %q, want %q", got, want)
	}

	if _, err := os.Stat(filepath.Join(project, UpdatePendingFile)); !os.IsNotExist(err) {
		t.Fatalf("the marker exists: %v", err)
	}
}
