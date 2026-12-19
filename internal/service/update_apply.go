package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// The files of the project directory that the update of the runtime and
// umono upgrade share. Their names and rules are a contract between versions.
const (
	UpdateLockFile       = ".update-lock"        // its flock guards the rehearsal, the replacement of the files and the marker
	UpdatePendingFile    = ".update-pending"     // the marker of an update that is not confirmed yet
	PreviousBinaryName   = "umono.previous"      // the binary that the last update replaced
	PreviousManifestName = "umono.json.previous" // the umono.json that the last update replaced
)

// errUpdateLocked is returned by lockUpdate when another process holds the
// update lock.
var errUpdateLocked = errors.New("another process holds " + UpdateLockFile)

// lockUpdate takes the update lock of dir, a flock on its .update-lock,
// without waiting. A lock that another process holds is errUpdateLocked. The
// returned function releases the lock. The file is not removed: the
// operating system releases the lock of a process that dies, and Go opens
// files with O_CLOEXEC, so an exec releases it too.
func lockUpdate(dir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, UpdateLockFile), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("failed to open %s: %w", UpdateLockFile, err)
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errUpdateLocked
		}
		return nil, fmt.Errorf("failed to lock %s: %w", UpdateLockFile, err)
	}

	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

// pendingExists reports whether dir has an .update-pending.
func pendingExists(dir string) (bool, error) {
	_, err := os.Stat(filepath.Join(dir, UpdatePendingFile))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, err
	}
}

// pendingMarker is the JSON of .update-pending. The update writes only the
// version; the new binary adds its own fields at startup.
type pendingMarker struct {
	Version string `json:"version"` // as 0.11.3, without a "v"
}

// writePending writes .update-pending in dir with version. It writes a
// temporary file next to it, syncs it and renames it into place, so the
// marker is never seen half written.
func writePending(dir, version string) error {
	data, err := json.Marshal(pendingMarker{Version: version})
	if err != nil {
		return fmt.Errorf("failed to write %s: %w", UpdatePendingFile, err)
	}

	path := filepath.Join(dir, UpdatePendingFile)
	tmp := path + ".tmp"

	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("failed to write %s: %w", UpdatePendingFile, err)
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
		return fmt.Errorf("failed to write %s: %w", UpdatePendingFile, err)
	}

	return nil
}

// renameFile renames a file. Only tests replace it, to make one rename fail.
var renameFile = os.Rename

// applyRelease puts the binary and umono.json that were extracted into
// releaseDir in place of those of projectDir and writes .update-pending with
// version.
//
// They are renamed into place, not copied, so the umono of the project is
// always a whole binary: the old one or the new one. The binary and
// umono.json that were in place are kept as umono.previous and
// umono.json.previous, which replace those of an earlier update. Before
// anything is replaced they are linked (copied where the file system has no
// hard links) to temporary names next to them.
//
// The binary and umono.json change together. If either cannot be replaced,
// or the previous files or the marker cannot be written, the old binary and
// umono.json are put back and no marker is written. Every error is an
// *UpdateCheckError of kind local_error.
func applyRelease(projectDir, releaseDir, version string) error {
	binaryPath := filepath.Join(projectDir, "umono")
	newBinaryPath := filepath.Join(releaseDir, "umono")
	manifestPath := filepath.Join(projectDir, "umono.json")
	newManifestPath := filepath.Join(releaseDir, "umono.json")
	previousBinary := filepath.Join(projectDir, PreviousBinaryName)
	previousManifest := filepath.Join(projectDir, PreviousManifestName)
	keptBinary := previousBinary + ".tmp"
	keptManifest := previousManifest + ".tmp"
	defer os.Remove(keptBinary)
	defer os.Remove(keptManifest)

	if err := linkOrCopy(binaryPath, keptBinary); err != nil {
		return &UpdateCheckError{
			Kind:    UpdateCheckLocalError,
			Message: fmt.Sprintf("failed to keep the existing binary: %v", err),
		}
	}

	if err := linkOrCopy(manifestPath, keptManifest); err != nil {
		return &UpdateCheckError{
			Kind:    UpdateCheckLocalError,
			Message: fmt.Sprintf("failed to keep the existing umono.json: %v", err),
		}
	}

	if err := renameFile(newBinaryPath, binaryPath); err != nil {
		return &UpdateCheckError{
			Kind:    UpdateCheckLocalError,
			Message: fmt.Sprintf("failed to install new binary: %v", err),
		}
	}

	if err := renameFile(newManifestPath, manifestPath); err != nil {
		return updateApplyError(putBack(fmt.Errorf("failed to install umono.json: %w", err), keptBinary, binaryPath, "", ""))
	}

	if err := renameFile(keptBinary, previousBinary); err != nil {
		return updateApplyError(putBack(fmt.Errorf("failed to keep the existing binary as %s: %w", PreviousBinaryName, err), keptBinary, binaryPath, keptManifest, manifestPath))
	}

	if err := renameFile(keptManifest, previousManifest); err != nil {
		return updateApplyError(putBack(fmt.Errorf("failed to keep the existing umono.json as %s: %w", PreviousManifestName, err), previousBinary, binaryPath, keptManifest, manifestPath))
	}

	if err := writePending(projectDir, version); err != nil {
		return updateApplyError(putBack(err, previousBinary, binaryPath, previousManifest, manifestPath))
	}

	return nil
}

// updateApplyError wraps err as an *UpdateCheckError of kind local_error.
func updateApplyError(err error) error {
	return &UpdateCheckError{
		Kind:    UpdateCheckLocalError,
		Message: err.Error(),
	}
}

// putBack renames oldBinary back to binaryPath and, when oldManifest is not
// "", oldManifest back to manifestPath. It returns cause, joined with the
// errors of putting them back.
func putBack(cause error, oldBinary, binaryPath, oldManifest, manifestPath string) error {
	errs := []error{cause}
	if err := renameFile(oldBinary, binaryPath); err != nil {
		errs = append(errs, fmt.Errorf("failed to put the old binary back: %w", err))
	}
	if oldManifest != "" {
		if err := renameFile(oldManifest, manifestPath); err != nil {
			errs = append(errs, fmt.Errorf("failed to put the old umono.json back: %w", err))
		}
	}
	return errors.Join(errs...)
}

// linkOrCopy makes dst a hard link of src, or a copy of it where the file
// system has no hard links. An existing dst is replaced.
func linkOrCopy(src, dst string) error {
	if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	if err := copyFile(src, dst); err != nil {
		os.Remove(dst)
		return err
	}
	return nil
}

// copyFile copies the bytes and the mode of src to dst.
func copyFile(src, dst string) error {
	sourceFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sourceFile.Close()

	sourceInfo, err := sourceFile.Stat()
	if err != nil {
		return err
	}

	destFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, sourceInfo.Mode())
	if err != nil {
		return err
	}

	_, copyErr := io.Copy(destFile, sourceFile)
	if copyErr == nil {
		copyErr = destFile.Sync()
	}
	closeErr := destFile.Close()

	if copyErr != nil {
		return copyErr
	}

	return closeErr
}
