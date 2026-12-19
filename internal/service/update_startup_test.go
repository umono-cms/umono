package service

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadMarkerMissingFile(t *testing.T) {
	dir := t.TempDir()

	m, fields, err := readMarker(dir)
	if err != nil {
		t.Fatalf("readMarker: %v", err)
	}
	if m != nil {
		t.Fatalf("readMarker returned %+v, want nil", m)
	}
	if fields != nil {
		t.Fatalf("readMarker returned fields %+v, want nil", fields)
	}
}

func TestWriteMarkerRoundTrip(t *testing.T) {
	dir := t.TempDir()

	want := &startupMarker{
		Version:         "0.11.3",
		Attempted:       true,
		BackupTaken:     true,
		AllowThemeBreak: true,
		Rollback:        &startupRollback{Reason: UpdateReasonMigration, Detail: "a migration failed"},
	}
	if err := writeMarker(dir, want, nil); err != nil {
		t.Fatalf("writeMarker: %v", err)
	}

	got, _, err := readMarker(dir)
	if err != nil {
		t.Fatalf("readMarker: %v", err)
	}
	if got == nil {
		t.Fatal("readMarker returned nil")
	}
	if got.Version != want.Version {
		t.Errorf("version is %q, want %q", got.Version, want.Version)
	}
	if got.Attempted != want.Attempted {
		t.Errorf("attempted is %v, want %v", got.Attempted, want.Attempted)
	}
	if got.BackupTaken != want.BackupTaken {
		t.Errorf("backup_taken is %v, want %v", got.BackupTaken, want.BackupTaken)
	}
	if got.AllowThemeBreak != want.AllowThemeBreak {
		t.Errorf("allow_theme_break is %v, want %v", got.AllowThemeBreak, want.AllowThemeBreak)
	}
	if got.Rollback == nil {
		t.Fatal("rollback is nil")
	}
	if got.Rollback.Reason != want.Rollback.Reason {
		t.Errorf("rollback reason is %q, want %q", got.Rollback.Reason, want.Rollback.Reason)
	}
	if got.Rollback.Detail != want.Rollback.Detail {
		t.Errorf("rollback detail is %q, want %q", got.Rollback.Detail, want.Rollback.Detail)
	}
}

func TestWriteMarkerKeepsUnknownKey(t *testing.T) {
	dir := t.TempDir()

	fields := map[string]json.RawMessage{"future": json.RawMessage(`1`)}
	m := &startupMarker{Version: "0.11.3"}
	if err := writeMarker(dir, m, fields); err != nil {
		t.Fatalf("writeMarker: %v", err)
	}

	_, got, err := readMarker(dir)
	if err != nil {
		t.Fatalf("readMarker: %v", err)
	}
	raw, ok := got["future"]
	if !ok {
		t.Fatalf("the unknown key is gone: %+v", got)
	}
	if string(raw) != "1" {
		t.Errorf("the unknown key is %s, want 1", raw)
	}
}

func TestWriteFileAtomicLeavesNoTempFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")

	if err := writeFileAtomic(path, []byte("hello")); err != nil {
		t.Fatalf("writeFileAtomic: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(data) != "hello" {
		t.Errorf("the file holds %q, want %q", data, "hello")
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("the temporary file exists: %v", err)
	}
}

func TestRemoveDBFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "umono.db")

	for _, p := range []string{path, path + "-journal", path + "-wal", path + "-shm"} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	if err := removeDBFiles(path); err != nil {
		t.Fatalf("removeDBFiles: %v", err)
	}

	for _, p := range []string{path, path + "-journal", path + "-wal", path + "-shm"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s exists: %v", p, err)
		}
	}

	// The files are gone; a second call must not fail.
	if err := removeDBFiles(path); err != nil {
		t.Fatalf("removeDBFiles of missing files: %v", err)
	}
}

func TestSameVersion(t *testing.T) {
	if !sameVersion("0.11.3", "v0.11.3") {
		t.Error(`sameVersion("0.11.3", "v0.11.3") is false`)
	}
	if !sameVersion("v0.11.3", "0.11.3") {
		t.Error(`sameVersion("v0.11.3", "0.11.3") is false`)
	}
	if sameVersion("0.11.3", "0.11.2") {
		t.Error(`sameVersion("0.11.3", "0.11.2") is true`)
	}
}

// errRestart is the error of the restart of the tests of the rollback.
var errRestart = errors.New("restarted")

// rollbackSetup writes the files of an update that waits for a start in a new
// directory and returns it.
func rollbackSetup(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	files := map[string]string{
		"umono":               "new",
		"umono.previous":      "old",
		"umono.json":          "new json",
		"umono.json.previous": "old json",
		"umono.db":            "migrated",
		"umono.db-journal":    "journal",
		"umono.db.previous":   "backup",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	return dir
}

// rollbackStartup returns an UpdateStartup for dir whose restart records the
// binary it gets and returns errRestart.
func rollbackStartup(t *testing.T, dir string, backupTaken bool, restarts *[]string) *UpdateStartup {
	t.Helper()

	return &UpdateStartup{
		dir:     dir,
		version: "0.11.3",
		marker: &startupMarker{
			Version:     "0.11.3",
			Attempted:   true,
			BackupTaken: backupTaken,
		},
		restart: func(binary string) error {
			*restarts = append(*restarts, binary)
			return errRestart
		},
	}
}

// fileContent returns the content of the file name in dir.
func fileContent(t *testing.T, dir, name string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}

	return string(data)
}

// fileExists reports whether the file name exists in dir.
func fileExists(t *testing.T, dir, name string) bool {
	t.Helper()

	if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
		if os.IsNotExist(err) {
			return false
		}
		t.Fatalf("stat %s: %v", name, err)
	}

	return true
}

func TestUpdateStartupRollBack(t *testing.T) {
	dir := rollbackSetup(t)

	var restarts []string
	s := rollbackStartup(t, dir, true, &restarts)

	err := s.RollBack("migration", "v0.11.3/0-a: boom")
	if err == nil {
		t.Fatal("RollBack returned nil, want the error of the restart")
	}
	if !errors.Is(err, errRestart) {
		t.Errorf("RollBack returned %v, want the error of the restart", err)
	}

	// The old files are back in place.
	if got := fileContent(t, dir, "umono"); got != "old" {
		t.Errorf("umono holds %q, want %q", got, "old")
	}
	if got := fileContent(t, dir, "umono.json"); got != "old json" {
		t.Errorf("umono.json holds %q, want %q", got, "old json")
	}
	if got := fileContent(t, dir, "umono.db"); got != "backup" {
		t.Errorf("umono.db holds %q, want %q", got, "backup")
	}
	if fileExists(t, dir, "umono.db-journal") {
		t.Error("umono.db-journal exists")
	}

	// The previous files stay in place.
	if !fileExists(t, dir, "umono.db.previous") {
		t.Error("umono.db.previous is gone")
	}
	if !fileExists(t, dir, "umono.json.previous") {
		t.Error("umono.json.previous is gone")
	}
	if fileExists(t, dir, "umono.previous") {
		t.Error("umono.previous exists")
	}

	// The marker is gone and the rollback is recorded.
	if fileExists(t, dir, UpdatePendingFile) {
		t.Errorf("%s exists", UpdatePendingFile)
	}
	if got, want := fileContent(t, dir, UpdateRolledBackFile), `{"version":"0.11.3","reason":"migration","detail":"v0.11.3/0-a: boom"}`; got != want {
		t.Errorf("%s holds %s, want %s", UpdateRolledBackFile, got, want)
	}

	// The restart got the binary of the project directory.
	if len(restarts) != 1 {
		t.Fatalf("the restart was called %d times, want one", len(restarts))
	}
	if want := filepath.Join(dir, "umono"); restarts[0] != want {
		t.Errorf("the restart got %q, want %q", restarts[0], want)
	}
}

func TestUpdateStartupRollBackWithoutBackup(t *testing.T) {
	dir := rollbackSetup(t)

	var restarts []string
	s := rollbackStartup(t, dir, false, &restarts)

	if err := s.RollBack("migration", "v0.11.3/0-a: boom"); err == nil {
		t.Fatal("RollBack returned nil, want the error of the restart")
	}

	// Without a backup the database of the migration stays.
	if got := fileContent(t, dir, "umono.db"); got != "migrated" {
		t.Errorf("umono.db holds %q, want %q", got, "migrated")
	}
	if got := fileContent(t, dir, "umono.db-journal"); got != "journal" {
		t.Errorf("umono.db-journal holds %q, want %q", got, "journal")
	}

	// The other files are back in place.
	if got := fileContent(t, dir, "umono"); got != "old" {
		t.Errorf("umono holds %q, want %q", got, "old")
	}
	if got := fileContent(t, dir, "umono.json"); got != "old json" {
		t.Errorf("umono.json holds %q, want %q", got, "old json")
	}
}

func TestUpdateStartupRollBackWithoutPreviousBinary(t *testing.T) {
	dir := rollbackSetup(t)

	if err := os.Remove(filepath.Join(dir, "umono.previous")); err != nil {
		t.Fatalf("remove umono.previous: %v", err)
	}

	var restarts []string
	s := rollbackStartup(t, dir, true, &restarts)

	err := s.RollBack("migration", "v0.11.3/0-a: boom")
	if err == nil {
		t.Fatal("RollBack returned nil, want an error")
	}
	if errors.Is(err, errRestart) {
		t.Errorf("RollBack returned %v, want an error that is not the error of the restart", err)
	}
	if len(restarts) != 0 {
		t.Errorf("the restart was called %d times, want none", len(restarts))
	}

	// The marker holds the rollback.
	m, _, err := readMarker(dir)
	if err != nil {
		t.Fatalf("readMarker: %v", err)
	}
	if m == nil {
		t.Fatal("the marker is gone")
	}
	if m.Rollback == nil {
		t.Fatal("the rollback is not in the marker")
	}
	if m.Rollback.Reason != "migration" {
		t.Errorf("the reason is %q, want %q", m.Rollback.Reason, "migration")
	}
	if m.Rollback.Detail != "v0.11.3/0-a: boom" {
		t.Errorf("the detail is %q, want %q", m.Rollback.Detail, "v0.11.3/0-a: boom")
	}
}

func TestUpdateStartupAttempting(t *testing.T) {
	dir := t.TempDir()

	s := &UpdateStartup{dir: dir, version: "0.11.3"}
	if s.Attempting() {
		t.Error("Attempting is true without a marker")
	}
	if s.AllowThemeBreak() {
		t.Error("AllowThemeBreak is true without a marker")
	}

	s.marker = &startupMarker{Version: "0.11.3"}
	if !s.Attempting() {
		t.Error("Attempting is false with a marker")
	}
	if s.AllowThemeBreak() {
		t.Error("AllowThemeBreak is true without the permission of the marker")
	}

	s.marker.AllowThemeBreak = true
	if !s.AllowThemeBreak() {
		t.Error("AllowThemeBreak is false with the permission of the marker")
	}
}

func TestUpdateStartupRollBackWithoutMarker(t *testing.T) {
	dir := t.TempDir()

	var restarts []string
	s := &UpdateStartup{
		dir:     dir,
		version: "0.11.3",
		restart: func(binary string) error {
			restarts = append(restarts, binary)
			return errors.New("restarted")
		},
	}

	if err := s.RollBack("migration", "boom"); err == nil {
		t.Fatal("RollBack returned nil, want an error")
	}
	if len(restarts) != 0 {
		t.Errorf("the restart was called %d times, want none", len(restarts))
	}
}

func TestRemoveSideFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "umono.db")

	for _, p := range []string{path, path + "-journal", path + "-wal", path + "-shm"} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	if err := removeSideFiles(path); err != nil {
		t.Fatalf("removeSideFiles: %v", err)
	}

	for _, p := range []string{path + "-journal", path + "-wal", path + "-shm"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s exists: %v", p, err)
		}
	}

	// The database itself stays.
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the database is gone: %v", err)
	}

	// The files are gone; a second call must not fail.
	if err := removeSideFiles(path); err != nil {
		t.Fatalf("removeSideFiles of missing files: %v", err)
	}
}

// startupRestart returns a restart that records the binary it gets in
// restarts and returns errRestart.
func startupRestart(restarts *[]string) func(binary string) error {
	return func(binary string) error {
		*restarts = append(*restarts, binary)
		return errRestart
	}
}

// writePendingMarker writes .update-pending in dir with the given JSON.
func writePendingMarker(t *testing.T, dir, content string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, UpdatePendingFile), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", UpdatePendingFile, err)
	}
}

// markerFields returns the fields of .update-pending in dir.
func markerFields(t *testing.T, dir string) map[string]any {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(dir, UpdatePendingFile))
	if err != nil {
		t.Fatalf("read %s: %v", UpdatePendingFile, err)
	}

	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("unmarshal %s: %v", UpdatePendingFile, err)
	}

	return fields
}

func TestBeginUpdateStartupWithoutMarker(t *testing.T) {
	dir := t.TempDir()

	// A backup that was written half by a process that died.
	for _, name := range []string{UpdateBackupTempName, UpdateBackupTempName + "-journal"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("half"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	var restarts []string
	s, err := BeginUpdateStartup(dir, "0.11.3", startupRestart(&restarts))
	if err != nil {
		t.Fatalf("BeginUpdateStartup: %v", err)
	}
	if s == nil {
		t.Fatal("BeginUpdateStartup returned nil")
	}
	if s.Attempting() {
		t.Error("Attempting is true without a marker")
	}
	if len(restarts) != 0 {
		t.Errorf("the restart was called %d times, want none", len(restarts))
	}

	// The half written backup is gone.
	if fileExists(t, dir, UpdateBackupTempName) {
		t.Errorf("%s exists", UpdateBackupTempName)
	}
	if fileExists(t, dir, UpdateBackupTempName+"-journal") {
		t.Errorf("%s-journal exists", UpdateBackupTempName)
	}
}

func TestBeginUpdateStartupWithMarker(t *testing.T) {
	dir := t.TempDir()
	writePendingMarker(t, dir, `{"version":"0.11.3"}`)

	var restarts []string
	s, err := BeginUpdateStartup(dir, "0.11.3", startupRestart(&restarts))
	if err != nil {
		t.Fatalf("BeginUpdateStartup: %v", err)
	}
	if s == nil {
		t.Fatal("BeginUpdateStartup returned nil")
	}
	if !s.Attempting() {
		t.Error("Attempting is false with a marker")
	}
	if len(restarts) != 0 {
		t.Errorf("the restart was called %d times, want none", len(restarts))
	}

	// The marker is marked as attempted.
	fields := markerFields(t, dir)
	if got, ok := fields["attempted"].(bool); !ok || !got {
		t.Errorf("attempted is %v, want true", fields["attempted"])
	}

	// The backup of the update is recorded.
	if err := s.BackupTaken(); err != nil {
		t.Fatalf("BackupTaken: %v", err)
	}

	fields = markerFields(t, dir)
	if got, ok := fields["backup_taken"].(bool); !ok || !got {
		t.Errorf("backup_taken is %v, want true", fields["backup_taken"])
	}
	if got, ok := fields["attempted"].(bool); !ok || !got {
		t.Errorf("attempted is %v, want true", fields["attempted"])
	}
}

func TestBeginUpdateStartupWithAllowThemeBreak(t *testing.T) {
	dir := t.TempDir()
	writePendingMarker(t, dir, `{"version":"0.11.3","allow_theme_break":true}`)

	var restarts []string
	s, err := BeginUpdateStartup(dir, "0.11.3", startupRestart(&restarts))
	if err != nil {
		t.Fatalf("BeginUpdateStartup: %v", err)
	}
	if s == nil {
		t.Fatal("BeginUpdateStartup returned nil")
	}
	if !s.AllowThemeBreak() {
		t.Error("AllowThemeBreak is false with the permission of the marker")
	}
}

func TestBeginUpdateStartupAfterACrashWithBackup(t *testing.T) {
	dir := rollbackSetup(t)
	writePendingMarker(t, dir, `{"version":"0.11.3","attempted":true,"backup_taken":true}`)

	var restarts []string
	s, err := BeginUpdateStartup(dir, "0.11.3", startupRestart(&restarts))
	if err == nil {
		t.Fatal("BeginUpdateStartup returned nil, want the error of the restart")
	}
	if !errors.Is(err, errRestart) {
		t.Errorf("BeginUpdateStartup returned %v, want the error of the restart", err)
	}
	if s != nil {
		t.Errorf("BeginUpdateStartup returned %+v, want nil", s)
	}

	// The rollback is recorded with the reason of the crash.
	record, _, err := readRolledBack(dir)
	if err != nil {
		t.Fatalf("readRolledBack: %v", err)
	}
	if record == nil {
		t.Fatalf("%s is gone", UpdateRolledBackFile)
	}
	if record.Reason != UpdateReasonCrash {
		t.Errorf("the reason is %q, want %q", record.Reason, UpdateReasonCrash)
	}
	if !strings.Contains(record.Detail, "after it took the update backup") {
		t.Errorf("the detail is %q, want it to mention the backup", record.Detail)
	}

	// The database is the backup of the update.
	if got := fileContent(t, dir, "umono.db"); got != "backup" {
		t.Errorf("umono.db holds %q, want %q", got, "backup")
	}
}

func TestBeginUpdateStartupAfterACrashWithoutBackup(t *testing.T) {
	dir := rollbackSetup(t)
	writePendingMarker(t, dir, `{"version":"0.11.3","attempted":true}`)

	var restarts []string
	s, err := BeginUpdateStartup(dir, "0.11.3", startupRestart(&restarts))
	if err == nil {
		t.Fatal("BeginUpdateStartup returned nil, want the error of the restart")
	}
	if !errors.Is(err, errRestart) {
		t.Errorf("BeginUpdateStartup returned %v, want the error of the restart", err)
	}
	if s != nil {
		t.Errorf("BeginUpdateStartup returned %+v, want nil", s)
	}

	record, _, err := readRolledBack(dir)
	if err != nil {
		t.Fatalf("readRolledBack: %v", err)
	}
	if record == nil {
		t.Fatalf("%s is gone", UpdateRolledBackFile)
	}
	if record.Reason != UpdateReasonCrash {
		t.Errorf("the reason is %q, want %q", record.Reason, UpdateReasonCrash)
	}

	// Without a backup the database of the migration stays.
	if got := fileContent(t, dir, "umono.db"); got != "migrated" {
		t.Errorf("umono.db holds %q, want %q", got, "migrated")
	}
}

func TestBeginUpdateStartupWithAnInterruptedRollback(t *testing.T) {
	dir := rollbackSetup(t)
	writePendingMarker(t, dir, `{"version":"0.11.3","attempted":true,"rollback":{"reason":"migration","detail":"d"}}`)

	var restarts []string
	s, err := BeginUpdateStartup(dir, "0.11.3", startupRestart(&restarts))
	if err == nil {
		t.Fatal("BeginUpdateStartup returned nil, want the error of the restart")
	}
	if !errors.Is(err, errRestart) {
		t.Errorf("BeginUpdateStartup returned %v, want the error of the restart", err)
	}
	if s != nil {
		t.Errorf("BeginUpdateStartup returned %+v, want nil", s)
	}
	if len(restarts) != 1 {
		t.Errorf("the restart was called %d times, want one", len(restarts))
	}

	record, _, err := readRolledBack(dir)
	if err != nil {
		t.Fatalf("readRolledBack: %v", err)
	}
	if record == nil {
		t.Fatalf("%s is gone", UpdateRolledBackFile)
	}
	if record.Reason != "migration" {
		t.Errorf("the reason is %q, want %q", record.Reason, "migration")
	}
	if record.Detail != "d" {
		t.Errorf("the detail is %q, want %q", record.Detail, "d")
	}
}

func TestBeginUpdateStartupWithARolledBackUpdate(t *testing.T) {
	dir := rollbackSetup(t)
	writePendingMarker(t, dir, `{"version":"0.11.3","attempted":true,"rollback":{"reason":"migration","detail":"d"}}`)

	var restarts []string
	s, err := BeginUpdateStartup(dir, "0.11.2", startupRestart(&restarts))
	if err != nil {
		t.Fatalf("BeginUpdateStartup: %v", err)
	}
	if s == nil {
		t.Fatal("BeginUpdateStartup returned nil")
	}
	if s.Attempting() {
		t.Error("Attempting is true after a rollback")
	}
	if len(restarts) != 0 {
		t.Errorf("the restart was called %d times, want none", len(restarts))
	}

	// The rollback is recorded.
	record, _, err := readRolledBack(dir)
	if err != nil {
		t.Fatalf("readRolledBack: %v", err)
	}
	if record == nil {
		t.Fatalf("%s is gone", UpdateRolledBackFile)
	}
	if record.Version != "0.11.3" {
		t.Errorf("the version is %q, want %q", record.Version, "0.11.3")
	}
	if record.Reason != "migration" {
		t.Errorf("the reason is %q, want %q", record.Reason, "migration")
	}
	if record.Detail != "d" {
		t.Errorf("the detail is %q, want %q", record.Detail, "d")
	}

	// The marker is gone.
	if fileExists(t, dir, UpdatePendingFile) {
		t.Errorf("%s exists", UpdatePendingFile)
	}
}

func TestUpdateStartupConfirm(t *testing.T) {
	dir := t.TempDir()
	writePendingMarker(t, dir, `{"version":"0.11.3"}`)

	var restarts []string
	s, err := BeginUpdateStartup(dir, "0.11.3", startupRestart(&restarts))
	if err != nil {
		t.Fatalf("BeginUpdateStartup: %v", err)
	}
	if !s.Attempting() {
		t.Fatal("Attempting is false with a marker")
	}

	if err := s.Confirm(); err != nil {
		t.Fatalf("Confirm: %v", err)
	}

	if fileExists(t, dir, UpdatePendingFile) {
		t.Errorf("%s exists", UpdatePendingFile)
	}
	if s.Attempting() {
		t.Error("Attempting is true after Confirm")
	}
}

func TestUpdateStartupConfirmRemovesTheRolledBackRecord(t *testing.T) {
	dir := t.TempDir()
	writePendingMarker(t, dir, `{"version":"0.11.3"}`)

	var restarts []string
	s, err := BeginUpdateStartup(dir, "0.11.3", startupRestart(&restarts))
	if err != nil {
		t.Fatalf("BeginUpdateStartup: %v", err)
	}

	// The record of the rollback of this version goes.
	if err := writeRolledBack(dir, rolledBackRecord{Version: "0.11.3", Reason: "crash", Detail: "d"}); err != nil {
		t.Fatalf("writeRolledBack: %v", err)
	}
	if err := s.Confirm(); err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	if fileExists(t, dir, UpdateRolledBackFile) {
		t.Errorf("%s exists", UpdateRolledBackFile)
	}
}

func TestUpdateStartupConfirmKeepsANewerRolledBackRecord(t *testing.T) {
	dir := t.TempDir()
	writePendingMarker(t, dir, `{"version":"0.11.3"}`)

	var restarts []string
	s, err := BeginUpdateStartup(dir, "0.11.3", startupRestart(&restarts))
	if err != nil {
		t.Fatalf("BeginUpdateStartup: %v", err)
	}

	// The record of the rollback of a newer version stays.
	if err := writeRolledBack(dir, rolledBackRecord{Version: "0.11.4", Reason: "crash", Detail: "d"}); err != nil {
		t.Fatalf("writeRolledBack: %v", err)
	}
	if err := s.Confirm(); err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	if !fileExists(t, dir, UpdateRolledBackFile) {
		t.Errorf("%s is gone", UpdateRolledBackFile)
	}
}

func TestUpdateStartupBackupTakenWithoutMarker(t *testing.T) {
	dir := t.TempDir()

	s := &UpdateStartup{dir: dir, version: "0.11.3"}
	if err := s.BackupTaken(); err != nil {
		t.Fatalf("BackupTaken: %v", err)
	}
	if fileExists(t, dir, UpdatePendingFile) {
		t.Errorf("%s exists", UpdatePendingFile)
	}
}

func TestUpdateStartupConfirmWithoutMarker(t *testing.T) {
	dir := t.TempDir()

	s := &UpdateStartup{dir: dir, version: "0.11.3"}
	if err := s.Confirm(); err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	if fileExists(t, dir, UpdatePendingFile) {
		t.Errorf("%s exists", UpdatePendingFile)
	}
}
