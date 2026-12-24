package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// UpdateBackupName is the update backup of the database, next to umono.db.
const UpdateBackupName = "umono.db.previous"

// UpdateBackupTempName is where the update backup is written before it is
// renamed to UpdateBackupName.
const UpdateBackupTempName = "umono.db.previous.tmp"

// The reasons of a rollback that are written to .update-rolled-back.
const (
	UpdateReasonMigration = "migration" // a migration failed
	UpdateReasonTheme     = "theme"     // the check of the active themes at startup failed
	UpdateReasonStartup   = "startup"   // the port or another step of startup failed
	UpdateReasonCrash     = "crash"     // the process died before it could report an error
)

// startupRollback is the rollback field of .update-pending.
type startupRollback struct {
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

// startupMarker is .update-pending as the new binary reads it.
type startupMarker struct {
	Version         string           `json:"version"`
	Attempted       bool             `json:"attempted,omitempty"`
	BackupTaken     bool             `json:"backup_taken,omitempty"`
	AllowThemeBreak bool             `json:"allow_theme_break,omitempty"`
	Rollback        *startupRollback `json:"rollback,omitempty"`
}

// writeFileAtomic writes data to path through path+".tmp": it writes the
// temporary file, syncs it, closes it and renames it into place with
// renameFile. On an error the temporary file is removed.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"

	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = renameFile(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}

	return nil
}

// readMarker reads .update-pending in dir. It returns nil, nil when the file
// does not exist. Besides the marker it returns the fields of the JSON as a
// map[string]json.RawMessage, so that fields this binary does not know are
// kept when the marker is written again.
func readMarker(dir string) (*startupMarker, map[string]json.RawMessage, error) {
	path := filepath.Join(dir, UpdatePendingFile)

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("read %s: %w", path, err)
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", path, err)
	}
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}

	var m startupMarker
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", path, err)
	}

	return &m, fields, nil
}

// writeMarker writes the marker to .update-pending in dir with
// writeFileAtomic. It starts from fields (may be nil) and sets or deletes
// the keys version, attempted, backup_taken, allow_theme_break and rollback
// from m (a false bool and a nil rollback delete the key), so unknown keys
// stay.
func writeMarker(dir string, m *startupMarker, fields map[string]json.RawMessage) error {
	if fields == nil {
		fields = map[string]json.RawMessage{}
	}

	set := func(key string, value any, keep bool) error {
		if !keep {
			delete(fields, key)
			return nil
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		fields[key] = raw
		return nil
	}

	if err := set("version", m.Version, m.Version != ""); err != nil {
		return fmt.Errorf("failed to write %s: %w", UpdatePendingFile, err)
	}
	if err := set("attempted", m.Attempted, m.Attempted); err != nil {
		return fmt.Errorf("failed to write %s: %w", UpdatePendingFile, err)
	}
	if err := set("backup_taken", m.BackupTaken, m.BackupTaken); err != nil {
		return fmt.Errorf("failed to write %s: %w", UpdatePendingFile, err)
	}
	if err := set("allow_theme_break", m.AllowThemeBreak, m.AllowThemeBreak); err != nil {
		return fmt.Errorf("failed to write %s: %w", UpdatePendingFile, err)
	}
	if err := set("rollback", m.Rollback, m.Rollback != nil); err != nil {
		return fmt.Errorf("failed to write %s: %w", UpdatePendingFile, err)
	}

	data, err := json.Marshal(fields)
	if err != nil {
		return fmt.Errorf("failed to write %s: %w", UpdatePendingFile, err)
	}

	path := filepath.Join(dir, UpdatePendingFile)
	if err := writeFileAtomic(path, data); err != nil {
		return fmt.Errorf("failed to write %s: %w", UpdatePendingFile, err)
	}

	return nil
}

// writeRolledBack writes .update-rolled-back in dir with the record, with
// writeFileAtomic.
func writeRolledBack(dir string, record rolledBackRecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("failed to write %s: %w", UpdateRolledBackFile, err)
	}

	path := filepath.Join(dir, UpdateRolledBackFile)
	if err := writeFileAtomic(path, data); err != nil {
		return fmt.Errorf("failed to write %s: %w", UpdateRolledBackFile, err)
	}

	return nil
}

// removeSideFiles removes the side files of the database at path:
// path+"-journal", path+"-wal" and path+"-shm". Files that do not exist are
// ignored.
func removeSideFiles(path string) error {
	paths := []string{
		path + "-journal",
		path + "-wal",
		path + "-shm",
	}

	for _, p := range paths {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}

	return nil
}

// removeDBFiles removes the database at path and its side files path+"-journal",
// path+"-wal" and path+"-shm". Files that do not exist are ignored.
func removeDBFiles(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	return removeSideFiles(path)
}

// sameVersion reports whether the versions a and b are the same version,
// with or without a leading "v".
func sameVersion(a, b string) bool {
	return strings.TrimPrefix(a, "v") == strings.TrimPrefix(b, "v")
}

// UpdateStartup is the update that this start of Umono confirms or rolls
// back. Without .update-pending no update waits for the start.
type UpdateStartup struct {
	dir     string                     // the project directory
	version string                     // the version of this binary
	marker  *startupMarker             // nil when no update waits for this start
	fields  map[string]json.RawMessage // the fields of .update-pending
	restart func(binary string) error  // replaces the process with binary; returns only when it fails
}

// BeginUpdateStartup is the first step of a start of Umono after the port is
// taken, before any other step. The port in hand means that no other process
// runs the site. dir is the project directory, version the version of this
// binary and restart replaces the process with a binary, see RollBack.
//
// It reads the marker .update-pending of the directory and sees what the
// previous start left behind. A backup that was written half by a process
// that died is removed.
//
// Without a marker no update waits for this start. A marker with a rollback
// and the version of this binary means that a rollback was interrupted while
// this binary, the new one, was in place: the rollback is done again. A
// marker with a rollback and another version means that this is the previous
// binary and that the files of the rollback are in place: the record of the
// rollback is written and the marker is removed. A marker that was attempted
// and holds no rollback means that the earlier start of the new version died
// before it could report an error: the update is rolled back.
//
// Otherwise the marker is marked as attempted and written, and the update
// waits for this start.
func BeginUpdateStartup(dir, version string, restart func(binary string) error) (*UpdateStartup, error) {
	s := &UpdateStartup{
		dir:     dir,
		version: version,
		restart: restart,
	}

	// A backup that was written half by a process that died is of no use.
	if err := removeDBFiles(filepath.Join(dir, UpdateBackupTempName)); err != nil {
		return nil, fmt.Errorf("remove %s: %w", UpdateBackupTempName, err)
	}

	marker, fields, err := readMarker(dir)
	if err != nil {
		return nil, err
	}
	if marker == nil {
		return s, nil
	}

	s.marker = marker
	s.fields = fields

	if marker.Rollback != nil {
		if sameVersion(marker.Version, version) {
			// The rollback was interrupted while this binary, the new one,
			// was in place: it is done again.
			return nil, s.RollBack(marker.Rollback.Reason, marker.Rollback.Detail)
		}

		// This is the previous binary and the files of the rollback are in
		// place: the rollback is recorded and the update is not tried again.
		if err := writeRolledBack(dir, rolledBackRecord{
			Version: marker.Version,
			Reason:  marker.Rollback.Reason,
			Detail:  marker.Rollback.Detail,
		}); err != nil {
			return nil, fmt.Errorf("write %s: %w", UpdateRolledBackFile, err)
		}

		if err := os.Remove(filepath.Join(dir, UpdatePendingFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("remove %s: %w", UpdatePendingFile, err)
		}

		s.marker = nil
		s.fields = nil

		return s, nil
	}

	if marker.Attempted {
		// The earlier start of the new version died before it reported an
		// error: the update is rolled back.
		detail := "the new version ended without reporting an error, before it took an update backup"
		if marker.BackupTaken {
			detail = "the new version ended without reporting an error, after it took the update backup"
		}

		return nil, s.RollBack(UpdateReasonCrash, detail)
	}

	marker.Attempted = true
	if err := writeMarker(dir, marker, fields); err != nil {
		return nil, err
	}

	return s, nil
}

// Attempting reports whether an update waits for this start: there is an
// .update-pending in the project directory.
func (s *UpdateStartup) Attempting() bool {
	return s.marker != nil
}

// Version returns the version of the update that waits for this start, as
// .update-pending holds it, "" when no update waits.
func (s *UpdateStartup) Version() string {
	if s.marker == nil {
		return ""
	}
	return s.marker.Version
}

// AllowThemeBreak reports whether the update may break the active themes: an
// update waits for this start and the marker allows it.
func (s *UpdateStartup) AllowThemeBreak() bool {
	return s.marker != nil && s.marker.AllowThemeBreak
}

// BackupTaken records in .update-pending that this start took the update
// backup. It does nothing when no update waits for the start.
func (s *UpdateStartup) BackupTaken() error {
	if s.marker == nil {
		return nil
	}

	s.marker.BackupTaken = true
	if err := writeMarker(s.dir, s.marker, s.fields); err != nil {
		return err
	}

	return nil
}

// Confirm confirms the update when every step of the start is done: it
// removes .update-pending, and .update-rolled-back when the version of the
// record is the confirmed version or older. It does nothing when no update
// waits for the start.
func (s *UpdateStartup) Confirm() error {
	if s.marker == nil {
		return nil
	}

	if err := os.Remove(filepath.Join(s.dir, UpdatePendingFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", UpdatePendingFile, err)
	}

	confirmed, ok := ParseReleaseVersion(s.marker.Version)
	if !ok {
		// The version of the marker is not a release version: the record of
		// a rollback is kept.
		s.marker = nil
		s.fields = nil

		return nil
	}

	record, rolledBack, err := readRolledBack(s.dir)
	if err != nil {
		return err
	}
	if record != nil && !confirmed.less(rolledBack) {
		// The record of this version, or of an older one, goes. The record of
		// a newer version stays, so that version is still not tried again.
		if err := os.Remove(filepath.Join(s.dir, UpdateRolledBackFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", UpdateRolledBackFile, err)
		}
	}

	s.marker = nil
	s.fields = nil

	return nil
}

// RollBack rolls the update back to the previous version and restarts the
// process with it. It returns only when a step fails or restart returns.
//
// The database is restored from the backup of the update, when it took one,
// the umono.json from the one of the previous version, and the binary from
// umono.previous. The record of the rollback is written to
// .update-rolled-back and the marker .update-pending is removed, so the
// update is not tried again.
func (s *UpdateStartup) RollBack(reason, detail string) error {
	if s.marker == nil {
		return errors.New("no update waits for this start")
	}

	// The rollback is recorded in the marker first: a rollback that fails
	// later is seen by the next start.
	s.marker.Rollback = &startupRollback{Reason: reason, Detail: detail}
	if err := writeMarker(s.dir, s.marker, s.fields); err != nil {
		return fmt.Errorf("write %s: %w", UpdatePendingFile, err)
	}

	dbPath := filepath.Join(s.dir, "umono.db")

	if s.marker.BackupTaken {
		backup := filepath.Join(s.dir, UpdateBackupName)
		backupTemp := filepath.Join(s.dir, UpdateBackupTempName)

		if err := os.Remove(backupTemp); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", UpdateBackupTempName, err)
		}
		if err := copyFile(backup, backupTemp); err != nil {
			return fmt.Errorf("restore %s: %w", UpdateBackupName, err)
		}
		if err := removeSideFiles(dbPath); err != nil {
			return fmt.Errorf("remove the side files of %s: %w", "umono.db", err)
		}
		if err := renameFile(backupTemp, dbPath); err != nil {
			return fmt.Errorf("restore %s: %w", UpdateBackupName, err)
		}
	}

	previousManifest := filepath.Join(s.dir, PreviousManifestName)
	if _, err := os.Stat(previousManifest); err == nil {
		manifest := filepath.Join(s.dir, "umono.json")
		manifestTemp := filepath.Join(s.dir, "umono.json.previous.tmp")

		if err := os.Remove(manifestTemp); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", "umono.json.previous.tmp", err)
		}
		if err := copyFile(previousManifest, manifestTemp); err != nil {
			return fmt.Errorf("restore %s: %w", PreviousManifestName, err)
		}
		if err := renameFile(manifestTemp, manifest); err != nil {
			return fmt.Errorf("restore %s: %w", PreviousManifestName, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("check %s: %w", PreviousManifestName, err)
	}

	previousBinary := filepath.Join(s.dir, PreviousBinaryName)
	binary := filepath.Join(s.dir, "umono")
	if err := renameFile(previousBinary, binary); err != nil {
		return fmt.Errorf("restore %s: %w", PreviousBinaryName, err)
	}

	if err := writeRolledBack(s.dir, rolledBackRecord{
		Version: s.marker.Version,
		Reason:  reason,
		Detail:  detail,
	}); err != nil {
		return fmt.Errorf("write %s: %w", UpdateRolledBackFile, err)
	}

	if err := os.Remove(filepath.Join(s.dir, UpdatePendingFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", UpdatePendingFile, err)
	}

	absolute, err := filepath.Abs(binary)
	if err != nil {
		return fmt.Errorf("the path of %s: %w", binary, err)
	}

	if err := s.restart(absolute); err != nil {
		return err
	}

	return nil
}
