package service

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/umono-cms/trust"
)

// The most that is read of each file of a release.
const (
	MaxSignatureBytes = 4 << 10   // checksums.txt.minisig
	MaxChecksumsBytes = 64 << 10  // checksums.txt
	MaxArchiveBytes   = 100 << 20 // the archive of the platform
)

// unverifiedReleaseError reports a release whose signature is missing or
// does not verify. It is not the error of a round: the release is not
// applied and is recorded as unverified.
type unverifiedReleaseError struct {
	reason string
}

func (e *unverifiedReleaseError) Error() string { return e.reason }

// verifyChecksums downloads checksums.txt and checksums.txt.minisig of rel
// and verifies the signature with verifier for "umono@" + rel.Tag. It returns
// the lines of checksums.txt. A signature that is missing from the list of
// files or does not verify is an *unverifiedReleaseError; a download that
// fails is an *UpdateCheckError, even for a file in the list.
func verifyChecksums(ctx context.Context, client *http.Client, verifier *trust.ReleaseVerifier, rel latestRelease) (map[string]string, error) {
	checksumsURL, ok := rel.Assets["checksums.txt"]
	if !ok {
		return nil, &unverifiedReleaseError{"release " + rel.Tag + " lists no checksums.txt"}
	}

	signatureURL, ok := rel.Assets["checksums.txt.minisig"]
	if !ok {
		return nil, &unverifiedReleaseError{"release " + rel.Tag + " lists no checksums.txt.minisig"}
	}

	checksums, err := fetchLimited(ctx, client, checksumsURL, "", "checksums.txt", MaxChecksumsBytes, "64 KiB")
	if err != nil {
		return nil, err
	}

	signature, err := fetchLimited(ctx, client, signatureURL, "", "checksums.txt.minisig", MaxSignatureBytes, "4 KiB")
	if err != nil {
		return nil, err
	}

	if err := verifier.Verify(checksums, signature, "umono@"+rel.Tag); err != nil {
		return nil, &unverifiedReleaseError{"the signature of checksums.txt of release " + rel.Tag + " does not verify: " + err.Error()}
	}

	return parseChecksums(checksums), nil
}

// parseChecksums returns the lines of a checksums.txt: the file name mapped to
// its SHA-256 in lowercase hex. A line is a 64 character hex hash, spaces and
// a file name; other lines are skipped.
func parseChecksums(data []byte) map[string]string {
	sums := make(map[string]string)

	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}

		hash := fields[0]
		if len(hash) != 64 {
			continue
		}

		if !isHex(hash) {
			continue
		}

		sums[fields[1]] = strings.ToLower(hash)
	}

	return sums
}

// isHex reports whether s is a hexadecimal string.
func isHex(s string) bool {
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
		case r >= 'a' && r <= 'f':
		case r >= 'A' && r <= 'F':
		default:
			return false
		}
	}

	return len(s) > 0
}

// releaseArchiveName returns the name of the archive of a platform as
// .goreleaser.yaml names it, like umono_v0.11.3_Linux_x86_64.tar.gz for
// v0.11.3, linux and amd64. goos linux is Linux and darwin is Darwin, goarch
// amd64 is x86_64; other values are used as they are.
func releaseArchiveName(tag, goos, goarch string) string {
	osName := goos
	switch goos {
	case "linux":
		osName = "Linux"
	case "darwin":
		osName = "Darwin"
	}

	archName := goarch
	if goarch == "amd64" {
		archName = "x86_64"
	}

	return fmt.Sprintf("umono_%s_%s_%s.tar.gz", tag, osName, archName)
}

// hashWriter writes to a file and hashes what it writes. It keeps the error
// of the file so that a failure to write is told apart from a failure to read
// the body.
type hashWriter struct {
	file   *os.File
	hash   io.Writer
	length int64
	err    error
}

// Write writes p to the file and hashes it.
func (w *hashWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}

	n, err := w.file.Write(p)
	if err != nil {
		w.err = err
		return n, err
	}

	w.length += int64(n)

	if _, err := w.hash.Write(p[:n]); err != nil {
		w.err = err
		return n, err
	}

	return n, nil
}

// downloadRelease downloads the archive of rel for this platform
// (runtime.GOOS, runtime.GOARCH) into dir, checks it against its line in
// checksums, extracts umono and umono.json into dir and removes the archive.
// It removes dir first when it exists. Every error is an *UpdateCheckError.
func downloadRelease(ctx context.Context, client *http.Client, rel latestRelease, checksums map[string]string, dir string) error {
	name := releaseArchiveName(rel.Tag, runtime.GOOS, runtime.GOARCH)

	url, ok := rel.Assets[name]
	if !ok {
		return &UpdateCheckError{
			Kind:    UpdateCheckInvalidResponse,
			Message: "release " + rel.Tag + " has no " + name,
		}
	}

	want, ok := checksums[name]
	if !ok {
		return &UpdateCheckError{
			Kind:    UpdateCheckInvalidResponse,
			Message: "checksums.txt of release " + rel.Tag + " has no line for " + name,
		}
	}

	if err := os.RemoveAll(dir); err != nil {
		return &UpdateCheckError{
			Kind:    UpdateCheckLocalError,
			Message: fmt.Sprintf("remove %s: %v", dir, err),
		}
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return &UpdateCheckError{
			Kind:    UpdateCheckLocalError,
			Message: fmt.Sprintf("create %s: %v", dir, err),
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return &UpdateCheckError{
			Kind:    UpdateCheckUnreachable,
			Message: "ask " + url + ": " + err.Error(),
		}
	}

	req.Header.Set("User-Agent", "Umono")

	resp, err := client.Do(req)
	if err != nil {
		return &UpdateCheckError{
			Kind:    UpdateCheckUnreachable,
			Message: "ask " + url + ": " + err.Error(),
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &UpdateCheckError{
			Kind:    UpdateCheckHTTPError,
			Status:  resp.StatusCode,
			Message: fmt.Sprintf("%s answered %d", url, resp.StatusCode),
		}
	}

	archivePath := filepath.Join(dir, name)

	file, err := os.Create(archivePath)
	if err != nil {
		return &UpdateCheckError{
			Kind:    UpdateCheckLocalError,
			Message: fmt.Sprintf("create %s: %v", archivePath, err),
		}
	}

	hash := sha256.New()
	writer := &hashWriter{file: file, hash: hash}

	_, copyErr := io.Copy(writer, io.LimitReader(resp.Body, MaxArchiveBytes+1))
	closeErr := file.Close()

	if writer.err != nil {
		return &UpdateCheckError{
			Kind:    UpdateCheckLocalError,
			Message: fmt.Sprintf("write %s: %v", archivePath, writer.err),
		}
	}

	if closeErr != nil {
		return &UpdateCheckError{
			Kind:    UpdateCheckLocalError,
			Message: fmt.Sprintf("close %s: %v", archivePath, closeErr),
		}
	}

	if copyErr != nil {
		return &UpdateCheckError{
			Kind:    UpdateCheckUnreachable,
			Message: "ask " + url + ": " + copyErr.Error(),
		}
	}

	if writer.length > MaxArchiveBytes {
		return &UpdateCheckError{
			Kind:    UpdateCheckTooLarge,
			Message: name + " is larger than its limit of 100 MiB",
		}
	}

	got := hex.EncodeToString(hash.Sum(nil))
	if got != want {
		return &UpdateCheckError{
			Kind:    UpdateCheckChecksumMismatch,
			Message: name + " does not match its line in checksums.txt: expected " + want + ", got " + got + "; the archive may be corrupted or tampered with",
		}
	}

	if err := extractReleaseArchive(archivePath, dir); err != nil {
		return err
	}

	if err := os.Remove(archivePath); err != nil {
		return &UpdateCheckError{
			Kind:    UpdateCheckLocalError,
			Message: fmt.Sprintf("remove %s: %v", archivePath, err),
		}
	}

	return nil
}

// extractReleaseArchive writes umono and umono.json of the gzip compressed
// tar archive archivePath into dir. Every other entry is skipped. The errors
// are *UpdateCheckError.
func extractReleaseArchive(archivePath, dir string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return &UpdateCheckError{
			Kind:    UpdateCheckLocalError,
			Message: fmt.Sprintf("open %s: %v", archivePath, err),
		}
	}
	defer file.Close()

	gz, err := gzip.NewReader(file)
	if err != nil {
		return &UpdateCheckError{
			Kind:    UpdateCheckLocalError,
			Message: fmt.Sprintf("read the gzip stream of %s: %v", archivePath, err),
		}
	}
	defer gz.Close()

	tr := tar.NewReader(gz)

	found := map[string]bool{}

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return &UpdateCheckError{
				Kind:    UpdateCheckLocalError,
				Message: fmt.Sprintf("read the archive %s: %v", archivePath, err),
			}
		}

		if header.Typeflag != tar.TypeReg {
			continue
		}

		name := path.Clean(header.Name)

		mode := os.FileMode(0o644)
		switch name {
		case "umono":
			mode = 0o755
		case "umono.json":
			mode = 0o644
		default:
			continue
		}

		out, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
		if err != nil {
			return &UpdateCheckError{
				Kind:    UpdateCheckLocalError,
				Message: fmt.Sprintf("create %s: %v", filepath.Join(dir, name), err),
			}
		}

		if _, err := io.Copy(out, tr); err != nil {
			out.Close()
			return &UpdateCheckError{
				Kind:    UpdateCheckLocalError,
				Message: fmt.Sprintf("write %s: %v", filepath.Join(dir, name), err),
			}
		}

		if err := out.Close(); err != nil {
			return &UpdateCheckError{
				Kind:    UpdateCheckLocalError,
				Message: fmt.Sprintf("close %s: %v", filepath.Join(dir, name), err),
			}
		}

		if err := os.Chmod(filepath.Join(dir, name), mode); err != nil {
			return &UpdateCheckError{
				Kind:    UpdateCheckLocalError,
				Message: fmt.Sprintf("chmod %s: %v", filepath.Join(dir, name), err),
			}
		}

		found[name] = true
	}

	for _, name := range []string{"umono", "umono.json"} {
		if !found[name] {
			return &UpdateCheckError{
				Kind:    UpdateCheckInvalidResponse,
				Message: "the archive " + filepath.Base(archivePath) + " has no " + name,
			}
		}
	}

	return nil
}
