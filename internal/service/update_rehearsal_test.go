package service

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// writeCheckBinary writes an executable shell script named umono into a new
// temporary directory and returns its path. The script is "#!/bin/sh\n"
// followed by body.
func writeCheckBinary(t *testing.T, body string) string {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, "umono")

	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatalf("write the check binary: %v", err)
	}

	return path
}

// writeReportBinary writes a check binary that writes report as JSON to
// stdout and exits with code. The JSON is written with json.Marshal to the
// file report.json in a new temporary directory, and the script cats that
// file with its path in single quotes.
func writeReportBinary(t *testing.T, report any, code int) string {
	t.Helper()

	dir := t.TempDir()

	data, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal the report: %v", err)
	}

	reportPath := filepath.Join(dir, "report.json")
	if err := os.WriteFile(reportPath, data, 0o644); err != nil {
		t.Fatalf("write the report: %v", err)
	}

	body := "cat '" + reportPath + "'\nexit " + strconv.Itoa(code)

	return writeCheckBinary(t, body)
}

// passingReport returns the report of a check that passed.
func passingReport() map[string]any {
	return map[string]any{
		"version":  "0.11.3",
		"passed":   true,
		"failures": []any{},
	}
}

func TestRehearsePasses(t *testing.T) {
	binary := writeReportBinary(t, passingReport(), 0)

	failure, err := rehearse(context.Background(), binary, t.TempDir(), time.Minute)
	if err != nil {
		t.Fatalf("rehearse: %v", err)
	}

	if failure != nil {
		t.Fatalf("the check passed, want no failure, got %+v", failure)
	}
}

func TestRehearseRunsCheckInDir(t *testing.T) {
	dir := t.TempDir()

	report, err := json.Marshal(passingReport())
	if err != nil {
		t.Fatalf("marshal the report: %v", err)
	}

	reportPath := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(reportPath, report, 0o644); err != nil {
		t.Fatalf("write the report: %v", err)
	}

	body := `[ "$1" = check ] || exit 9` + "\n" +
		`pwd > ran-in` + "\n" +
		`cat '` + reportPath + `'`

	binary := writeCheckBinary(t, body)

	failure, err := rehearse(context.Background(), binary, dir, time.Minute)
	if err != nil {
		t.Fatalf("rehearse: %v", err)
	}

	if failure != nil {
		t.Fatalf("the check passed, want no failure, got %+v", failure)
	}

	data, err := os.ReadFile(filepath.Join(dir, "ran-in"))
	if err != nil {
		t.Fatalf("read ran-in: %v", err)
	}

	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("eval the symlinks of the dir: %v", err)
	}

	got, err := filepath.EvalSymlinks(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("eval the symlinks of the dir of the check: %v", err)
	}

	if got != want {
		t.Fatalf("the check ran in %q, want %q", got, want)
	}
}

func TestRehearseThemeFailures(t *testing.T) {
	report := map[string]any{
		"version": "0.11.3",
		"passed":  false,
		"failures": []any{
			map[string]any{"kind": "theme", "theme": "umono/folio/0.1.0", "rule": "rule a"},
			map[string]any{"kind": "theme", "theme": "acme/minimal/0.6.3", "rule": "rule b"},
		},
	}

	binary := writeReportBinary(t, report, 1)

	failure, err := rehearse(context.Background(), binary, t.TempDir(), time.Minute)
	if err != nil {
		t.Fatalf("rehearse: %v", err)
	}

	if failure == nil {
		t.Fatal("the check failed, want a failure")
	}

	if failure.Reason != "theme" {
		t.Fatalf("the reason is %q, want %q", failure.Reason, "theme")
	}

	want := "umono/folio/0.1.0: rule a\nacme/minimal/0.6.3: rule b"
	if failure.Detail != want {
		t.Fatalf("the detail is %q, want %q", failure.Detail, want)
	}
}

func TestRehearseFirstFailureThatIsNotATheme(t *testing.T) {
	report := map[string]any{
		"version": "0.11.3",
		"passed":  false,
		"failures": []any{
			map[string]any{"kind": "theme", "theme": "umono/folio/0.1.0", "rule": "rule a"},
			map[string]any{"kind": "migration", "migration": "v0.11.3/0-x", "error": "boom"},
		},
	}

	binary := writeReportBinary(t, report, 1)

	failure, err := rehearse(context.Background(), binary, t.TempDir(), time.Minute)
	if err != nil {
		t.Fatalf("rehearse: %v", err)
	}

	if failure == nil {
		t.Fatal("the check failed, want a failure")
	}

	if failure.Reason != "migration" {
		t.Fatalf("the reason is %q, want %q", failure.Reason, "migration")
	}

	if !strings.Contains(failure.Detail, "v0.11.3/0-x: boom") {
		t.Fatalf("the detail %q does not hold the line of the migration", failure.Detail)
	}
}

func TestRehearseDatabaseFailure(t *testing.T) {
	report := map[string]any{
		"version": "0.11.3",
		"passed":  false,
		"failures": []any{
			map[string]any{"kind": "database", "reason": "skipped_migration", "error": "skipped"},
		},
	}

	binary := writeReportBinary(t, report, 1)

	failure, err := rehearse(context.Background(), binary, t.TempDir(), time.Minute)
	if err != nil {
		t.Fatalf("rehearse: %v", err)
	}

	if failure == nil {
		t.Fatal("the check failed, want a failure")
	}

	if failure.Reason != "database" {
		t.Fatalf("the reason is %q, want %q", failure.Reason, "database")
	}

	want := "skipped_migration: skipped"
	if failure.Detail != want {
		t.Fatalf("the detail is %q, want %q", failure.Detail, want)
	}
}

func TestRehearseUnknownKind(t *testing.T) {
	report := map[string]any{
		"version": "0.11.3",
		"passed":  false,
		"failures": []any{
			map[string]any{"kind": "future", "x": 1},
		},
	}

	binary := writeReportBinary(t, report, 1)

	failure, err := rehearse(context.Background(), binary, t.TempDir(), time.Minute)
	if err != nil {
		t.Fatalf("rehearse: %v", err)
	}

	if failure == nil {
		t.Fatal("the check failed, want a failure")
	}

	if failure.Reason != "future" {
		t.Fatalf("the reason is %q, want %q", failure.Reason, "future")
	}

	want, err := json.Marshal(map[string]any{"kind": "future", "x": 1})
	if err != nil {
		t.Fatalf("marshal the failure: %v", err)
	}

	if failure.Detail != string(want) {
		t.Fatalf("the detail is %q, want %q", failure.Detail, string(want))
	}
}

func TestRehearseNoReport(t *testing.T) {
	body := "i=1\nwhile [ $i -le 30 ]; do echo \"line $i\" >&2; i=$((i+1)); done\nexit 2"

	binary := writeCheckBinary(t, body)

	failure, err := rehearse(context.Background(), binary, t.TempDir(), time.Minute)
	if err != nil {
		t.Fatalf("rehearse: %v", err)
	}

	if failure == nil {
		t.Fatal("the check failed, want a failure")
	}

	if failure.Reason != UpdateReasonCheckError {
		t.Fatalf("the reason is %q, want %q", failure.Reason, UpdateReasonCheckError)
	}

	if !strings.Contains(failure.Detail, "line 30") {
		t.Fatalf("the detail %q does not hold the last line", failure.Detail)
	}

	if !strings.Contains(failure.Detail, "line 11") {
		t.Fatalf("the detail %q does not hold line 11", failure.Detail)
	}

	if strings.Contains(failure.Detail, "line 10\n") {
		t.Fatalf("the detail %q holds line 10", failure.Detail)
	}

	if strings.HasPrefix(failure.Detail, "line 10") {
		t.Fatalf("the detail %q starts with line 10", failure.Detail)
	}
}

func TestRehearseNoReportNoStderr(t *testing.T) {
	binary := writeCheckBinary(t, "exit 2")

	failure, err := rehearse(context.Background(), binary, t.TempDir(), time.Minute)
	if err != nil {
		t.Fatalf("rehearse: %v", err)
	}

	if failure == nil {
		t.Fatal("the check failed, want a failure")
	}

	if failure.Reason != UpdateReasonCheckError {
		t.Fatalf("the reason is %q, want %q", failure.Reason, UpdateReasonCheckError)
	}

	if !strings.Contains(failure.Detail, "exit status 2") {
		t.Fatalf("the detail %q does not hold the exit status", failure.Detail)
	}
}

func TestRehearseEmptyOutputWithZeroExit(t *testing.T) {
	binary := writeCheckBinary(t, "exit 0")

	failure, err := rehearse(context.Background(), binary, t.TempDir(), time.Minute)
	if err != nil {
		t.Fatalf("rehearse: %v", err)
	}

	if failure == nil {
		t.Fatal("the check failed, want a failure")
	}

	if failure.Reason != UpdateReasonCheckError {
		t.Fatalf("the reason is %q, want %q", failure.Reason, UpdateReasonCheckError)
	}
}

func TestRehearsePassedReportWithNonZeroExit(t *testing.T) {
	binary := writeReportBinary(t, passingReport(), 3)

	failure, err := rehearse(context.Background(), binary, t.TempDir(), time.Minute)
	if err != nil {
		t.Fatalf("rehearse: %v", err)
	}

	if failure == nil {
		t.Fatal("the check failed, want a failure")
	}

	if failure.Reason != UpdateReasonCheckError {
		t.Fatalf("the reason is %q, want %q", failure.Reason, UpdateReasonCheckError)
	}

	if !strings.Contains(failure.Detail, "exit status 3") {
		t.Fatalf("the detail %q does not hold the exit status", failure.Detail)
	}
}

func TestRehearseFailedReportWithZeroExit(t *testing.T) {
	report := map[string]any{
		"version": "0.11.3",
		"passed":  false,
		"failures": []any{
			map[string]any{"kind": "migration", "migration": "v0.11.3/0-x", "error": "boom"},
		},
	}

	binary := writeReportBinary(t, report, 0)

	failure, err := rehearse(context.Background(), binary, t.TempDir(), time.Minute)
	if err != nil {
		t.Fatalf("rehearse: %v", err)
	}

	if failure == nil {
		t.Fatal("the check failed, want a failure")
	}

	if failure.Reason != "migration" {
		t.Fatalf("the reason is %q, want %q", failure.Reason, "migration")
	}
}

func TestRehearseTooLargeReport(t *testing.T) {
	binary := writeCheckBinary(t, "yes | head -c 2000000")

	failure, err := rehearse(context.Background(), binary, t.TempDir(), time.Minute)
	if err != nil {
		t.Fatalf("rehearse: %v", err)
	}

	if failure == nil {
		t.Fatal("the check failed, want a failure")
	}

	if failure.Reason != UpdateReasonCheckError {
		t.Fatalf("the reason is %q, want %q", failure.Reason, UpdateReasonCheckError)
	}
}

func TestRehearseTimeout(t *testing.T) {
	binary := writeCheckBinary(t, "exec sleep 30")

	start := time.Now()

	failure, err := rehearse(context.Background(), binary, t.TempDir(), 300*time.Millisecond)
	if err != nil {
		t.Fatalf("rehearse: %v", err)
	}

	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("the check took %s, want it to stop at its time limit", took)
	}

	if failure == nil {
		t.Fatal("the check timed out, want a failure")
	}

	if failure.Reason != UpdateReasonCheckTimeout {
		t.Fatalf("the reason is %q, want %q", failure.Reason, UpdateReasonCheckTimeout)
	}

	if !strings.Contains(failure.Detail, "did not finish in 300ms") {
		t.Fatalf("the detail %q does not hold the time limit", failure.Detail)
	}
}

func TestRehearseCanceled(t *testing.T) {
	binary := writeCheckBinary(t, "exec sleep 30")

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()

	failure, err := rehearse(ctx, binary, t.TempDir(), time.Minute)
	if err == nil {
		t.Fatal("the check was canceled, want an error")
	}

	if failure != nil {
		t.Fatalf("the check was canceled, want no failure, got %+v", failure)
	}
}

func TestRehearseMissingBinary(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "umono")

	failure, err := rehearse(context.Background(), binary, t.TempDir(), time.Minute)
	if err != nil {
		t.Fatalf("rehearse: %v", err)
	}

	if failure == nil {
		t.Fatal("the check failed, want a failure")
	}

	if failure.Reason != UpdateReasonCheckError {
		t.Fatalf("the reason is %q, want %q", failure.Reason, UpdateReasonCheckError)
	}

	if !strings.HasPrefix(failure.Detail, "run ") {
		t.Fatalf("the detail %q does not start with \"run \"", failure.Detail)
	}
}

func TestTailBufferLastLines(t *testing.T) {
	buf := &tailBuffer{limit: 8}

	if _, err := buf.Write([]byte("a\nb\n")); err != nil {
		t.Fatalf("write: %v", err)
	}

	if _, err := buf.Write([]byte("c\ndddd\n")); err != nil {
		t.Fatalf("write: %v", err)
	}

	got := buf.lastLines(2)
	want := []string{"c", "dddd"}

	if len(got) != len(want) {
		t.Fatalf("the last lines are %q, want %q", got, want)
	}

	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("the last lines are %q, want %q", got, want)
		}
	}

	empty := &tailBuffer{limit: 8}
	if lines := empty.lastLines(2); lines != nil {
		t.Fatalf("the last lines of an empty buffer are %q, want nil", lines)
	}
}
