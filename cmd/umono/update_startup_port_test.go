package main

import (
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/service"
)

// projectFiles returns the content of every file in dir by its path.
func projectFiles(t *testing.T, dir string) map[string]string {
	t.Helper()

	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		files[path] = string(content)
		return err
	})
	if err != nil {
		t.Fatalf("read the files of the project: %v", err)
	}

	return files
}

// TestStartupChangesNothingWhenThePortIsInUse: another process, for example
// the old version of the site, uses the port: the start ends with an error
// that names the port, no file of the project changes and nothing is rolled
// back.
func TestStartupChangesNothingWhenThePortIsInUse(t *testing.T) {
	rollback := map[string]any{"reason": "migration", "detail": "v0.11.3/0-test: boom"}

	tests := []struct {
		name   string
		backup bool
		marker map[string]any
	}{
		{"the first start of an update", false, map[string]any{"version": "0.11.3"}},
		{"an attempted update with a backup", true, map[string]any{
			"version": "0.11.3", "attempted": true, "backup_taken": true,
		}},
		{"an interrupted rollback", true, map[string]any{
			"version": "0.11.3", "attempted": true, "backup_taken": true, "rollback": rollback,
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newStartupProject(t)
			writeStartupMarker(t, dir, tt.marker)

			// A rollback would replace umono.db with this backup.
			if tt.backup {
				startupDBWithTable(t, filepath.Join(dir, service.UpdateBackupName))
			}

			// A start hashes these credentials and clears them in .env.
			env := []byte("USERNAME=admin\nPASSWORD=password\n")
			if err := os.WriteFile(filepath.Join(dir, ".env"), env, 0o644); err != nil {
				t.Fatalf("write .env: %v", err)
			}

			before := projectFiles(t, dir)
			port := portOf(localListener(t))

			cmd, out := startStartupHelper(t, dir, "0.11.3", "apply",
				"PORT="+port, startupPortWaitEnv+"=300ms")

			timer := time.AfterFunc(60*time.Second, func() { _ = cmd.Process.Kill() })
			defer timer.Stop()

			_ = cmd.Wait()
			if code := cmd.ProcessState.ExitCode(); code != 1 {
				t.Errorf("the exit code is %d, want 1\n%s", code, out.String())
			}

			if want := "port " + port + " is in use. Stop the process"; !strings.Contains(out.String(), want) {
				t.Errorf("the output does not hold %q\n%s", want, out.String())
			}
			if strings.Contains(out.String(), "helper 0.11.2 started") {
				t.Errorf("the previous version started\n%s", out.String())
			}

			after := projectFiles(t, dir)
			for path, content := range after {
				if old, ok := before[path]; !ok {
					t.Errorf("%s was created", path)
				} else if old != content {
					t.Errorf("%s changed", path)
				}
			}
			for path := range before {
				if _, ok := after[path]; !ok {
					t.Errorf("%s was removed", path)
				}
			}
		})
	}
}

// TestStartupContinuesWhenThePortBecomesFree: the old process stops while
// the new version waits for the port, as after umono restart: the start goes
// on and the update is confirmed.
func TestStartupContinuesWhenThePortBecomesFree(t *testing.T) {
	dir := newStartupProject(t)
	before := projectFiles(t, dir)

	old := localListener(t)

	cmd, out := startStartupHelper(t, dir, "0.11.3", "apply",
		"PORT="+portOf(old), startupPortWaitEnv+"=60s")

	waitForOutput(t, out, "", "is in use, waiting")

	if got := projectFiles(t, dir); !reflect.DeepEqual(got, before) {
		t.Errorf("a file of the project changed while the port was in use\n%s", out.String())
	}

	old.Close()

	waitForOutput(t, out, "", "listening on")
	waitForPendingGone(t, dir, out)

	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	if got, want := appliedUpdatesOf(t, dir), []string{"0.11.3"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the history of the applied updates holds %v, want %v\n%s", got, want, out.String())
	}
}

// TestStartupAnswersARequestAfterTheMigrations: a request that comes while a
// migration runs is not refused, it is answered when the start is done. The
// update is confirmed only then: until the end of the migration the marker,
// the record of the earlier rollback and the history stay as they are.
func TestStartupAnswersARequestAfterTheMigrations(t *testing.T) {
	dir := newStartupProject(t)

	rolledBack := filepath.Join(dir, service.UpdateRolledBackFile)
	if err := os.WriteFile(rolledBack, []byte(`{"version":"0.11.3","reason":"crash","detail":"d"}`), 0o644); err != nil {
		t.Fatalf("write %s: %v", service.UpdateRolledBackFile, err)
	}

	addr := freeAddr(t)
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("split %s: %v", addr, err)
	}

	cmd, out := startStartupHelper(t, dir, "0.11.3", "wait", "PORT="+port)

	waitForOutput(t, out, "", "in the migration")

	type answer struct {
		status int
		err    error
	}
	answers := make(chan answer, 1)
	go func() {
		resp, err := http.Get("http://" + addr + "/admin/login")
		if err != nil {
			answers <- answer{err: err}
			return
		}
		resp.Body.Close()
		answers <- answer{status: resp.StatusCode}
	}()

	select {
	case got := <-answers:
		t.Fatalf("the request ended during the migration: %+v\n%s", got, out.String())
	case <-time.After(500 * time.Millisecond):
	}

	data, err := os.ReadFile(filepath.Join(dir, service.UpdatePendingFile))
	if err != nil {
		t.Fatalf("read %s: %v\n%s", service.UpdatePendingFile, err, out.String())
	}
	var marker map[string]any
	if err := json.Unmarshal(data, &marker); err != nil {
		t.Fatalf("unmarshal %s: %v", service.UpdatePendingFile, err)
	}
	want := map[string]any{"version": "0.11.3", "attempted": true, "backup_taken": true}
	if !reflect.DeepEqual(marker, want) {
		t.Errorf("%s holds %v, want %v", service.UpdatePendingFile, marker, want)
	}
	if _, err := os.Stat(rolledBack); err != nil {
		t.Errorf("stat %s during the migration: %v", service.UpdateRolledBackFile, err)
	}
	if got := appliedUpdatesOf(t, dir); len(got) != 0 {
		t.Errorf("the history holds %v during the migration, want it to be empty", got)
	}

	if err := os.WriteFile(filepath.Join(dir, startupContinueFile), nil, 0o644); err != nil {
		t.Fatalf("write %s: %v", startupContinueFile, err)
	}

	select {
	case got := <-answers:
		if got.err != nil || got.status != http.StatusOK {
			t.Fatalf("the answer is %+v, want the status %d\n%s", got, http.StatusOK, out.String())
		}
	case <-time.After(60 * time.Second):
		t.Fatalf("the request was not answered\n%s", out.String())
	}

	// The update is confirmed before the first answer.
	for _, name := range []string{service.UpdatePendingFile, service.UpdateRolledBackFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s exists after the answer: %v\n%s", name, err, out.String())
		}
	}

	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	if got, want := appliedUpdatesOf(t, dir), []string{"0.11.3"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the history of the applied updates holds %v, want %v\n%s", got, want, out.String())
	}
}
