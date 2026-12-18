package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// buildReleaseArchive returns a gzip compressed tar archive with a regular
// file entry for each name of files, in sorted order.
func buildReleaseArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()

	var buf bytes.Buffer

	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		content := files[name]

		header := &tar.Header{
			Name:     name,
			Mode:     0o644,
			Size:     int64(len(content)),
			Typeflag: tar.TypeReg,
		}

		if err := tw.WriteHeader(header); err != nil {
			t.Fatalf("write the header of %s: %v", name, err)
		}

		if _, err := tw.Write(content); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	if err := tw.Close(); err != nil {
		t.Fatalf("close the tar writer: %v", err)
	}

	if err := gz.Close(); err != nil {
		t.Fatalf("close the gzip writer: %v", err)
	}

	return buf.Bytes()
}

// sha256Hex returns the SHA-256 of b as lowercase hex.
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)

	return hex.EncodeToString(sum[:])
}

// checkError returns the *UpdateCheckError of err and fails when err is not
// one.
func checkError(t *testing.T, err error) *UpdateCheckError {
	t.Helper()

	if err == nil {
		t.Fatalf("the download returned nil, want an error")
	}

	var checkErr *UpdateCheckError
	if !errors.As(err, &checkErr) {
		t.Fatalf("err = %v, want an *UpdateCheckError", err)
	}

	return checkErr
}

func TestReleaseArchiveName(t *testing.T) {
	tests := []struct {
		tag    string
		goos   string
		goarch string
		want   string
	}{
		{tag: "v0.11.3", goos: "linux", goarch: "amd64", want: "umono_v0.11.3_Linux_x86_64.tar.gz"},
		{tag: "v0.11.3", goos: "darwin", goarch: "arm64", want: "umono_v0.11.3_Darwin_arm64.tar.gz"},
	}

	for _, tt := range tests {
		if got := releaseArchiveName(tt.tag, tt.goos, tt.goarch); got != tt.want {
			t.Fatalf("releaseArchiveName(%q, %q, %q) = %q, want %q", tt.tag, tt.goos, tt.goarch, got, tt.want)
		}
	}
}

func TestDownloadReleaseExtracts(t *testing.T) {
	name := releaseArchiveName("v0.11.3", runtime.GOOS, runtime.GOARCH)

	archive := buildReleaseArchive(t, map[string][]byte{
		"umono":      []byte("binary"),
		"umono.json": []byte("{}"),
		"README.md":  []byte("readme"),
		"LICENSE":    []byte("license"),
	})

	rs := newReleaseServer(t, map[string][]byte{name: archive})
	defer rs.Close()

	rel := releaseOf("v0.11.3", rs, name)

	dir := filepath.Join(t.TempDir(), ".update-download")

	checksums := map[string]string{name: sha256Hex(archive)}

	if err := downloadRelease(context.Background(), http.DefaultClient, rel, checksums, dir); err != nil {
		t.Fatalf("downloadRelease: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}

	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	sort.Strings(got)

	want := []string{"umono", "umono.json"}
	if len(got) != len(want) {
		t.Fatalf("the directory holds %v, want %v", got, want)
	}
	for i, name := range want {
		if got[i] != name {
			t.Fatalf("the directory holds %v, want %v", got, want)
		}
	}

	binary, err := os.ReadFile(filepath.Join(dir, "umono"))
	if err != nil {
		t.Fatalf("read umono: %v", err)
	}
	if string(binary) != "binary" {
		t.Fatalf("umono = %q, want %q", binary, "binary")
	}

	info, err := os.Stat(filepath.Join(dir, "umono"))
	if err != nil {
		t.Fatalf("stat umono: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Fatalf("the mode of umono is %v, want %v", got, os.FileMode(0o755))
	}

	meta, err := os.ReadFile(filepath.Join(dir, "umono.json"))
	if err != nil {
		t.Fatalf("read umono.json: %v", err)
	}
	if string(meta) != "{}" {
		t.Fatalf("umono.json = %q, want %q", meta, "{}")
	}

	if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
		t.Fatalf("the archive is still there: %v", err)
	}
}

func TestDownloadReleaseReplacesDir(t *testing.T) {
	name := releaseArchiveName("v0.11.3", runtime.GOOS, runtime.GOARCH)

	archive := buildReleaseArchive(t, map[string][]byte{
		"umono":      []byte("binary"),
		"umono.json": []byte("{}"),
	})

	rs := newReleaseServer(t, map[string][]byte{name: archive})
	defer rs.Close()

	rel := releaseOf("v0.11.3", rs, name)

	dir := filepath.Join(t.TempDir(), ".update-download")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stale"), []byte("stale"), 0o644); err != nil {
		t.Fatalf("write the stale file: %v", err)
	}

	checksums := map[string]string{name: sha256Hex(archive)}

	if err := downloadRelease(context.Background(), http.DefaultClient, rel, checksums, dir); err != nil {
		t.Fatalf("downloadRelease: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "stale")); !os.IsNotExist(err) {
		t.Fatalf("the stale file is still there: %v", err)
	}
}

func TestDownloadReleaseNoAsset(t *testing.T) {
	name := releaseArchiveName("v0.11.3", runtime.GOOS, runtime.GOARCH)

	rs := newReleaseServer(t, map[string][]byte{})
	defer rs.Close()

	rel := releaseOf("v0.11.3", rs)

	dir := filepath.Join(t.TempDir(), ".update-download")

	err := downloadRelease(context.Background(), http.DefaultClient, rel, map[string]string{name: sha256Hex(nil)}, dir)
	checkErr := checkError(t, err)

	if checkErr.Kind != UpdateCheckInvalidResponse {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckInvalidResponse)
	}

	if got := rs.total(); got != 0 {
		t.Fatalf("the server got %d requests, want none", got)
	}

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the directory exists: %v", err)
	}
}

func TestDownloadReleaseNoChecksumLine(t *testing.T) {
	name := releaseArchiveName("v0.11.3", runtime.GOOS, runtime.GOARCH)

	archive := buildReleaseArchive(t, map[string][]byte{
		"umono":      []byte("binary"),
		"umono.json": []byte("{}"),
	})

	rs := newReleaseServer(t, map[string][]byte{name: archive})
	defer rs.Close()

	rel := releaseOf("v0.11.3", rs, name)

	dir := filepath.Join(t.TempDir(), ".update-download")

	err := downloadRelease(context.Background(), http.DefaultClient, rel, map[string]string{}, dir)
	checkErr := checkError(t, err)

	if checkErr.Kind != UpdateCheckInvalidResponse {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckInvalidResponse)
	}

	if got := rs.total(); got != 0 {
		t.Fatalf("the server got %d requests, want none", got)
	}
}

func TestDownloadReleaseChecksumMismatch(t *testing.T) {
	name := releaseArchiveName("v0.11.3", runtime.GOOS, runtime.GOARCH)

	archive := buildReleaseArchive(t, map[string][]byte{
		"umono":      []byte("binary"),
		"umono.json": []byte("{}"),
	})

	rs := newReleaseServer(t, map[string][]byte{name: archive})
	defer rs.Close()

	rel := releaseOf("v0.11.3", rs, name)

	dir := filepath.Join(t.TempDir(), ".update-download")

	checksums := map[string]string{name: strings.Repeat("a", 64)}

	err := downloadRelease(context.Background(), http.DefaultClient, rel, checksums, dir)
	checkErr := checkError(t, err)

	if checkErr.Kind != UpdateCheckChecksumMismatch {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckChecksumMismatch)
	}

	if !strings.Contains(checkErr.Message, "tampered") {
		t.Fatalf("message = %q, want it to mention tampered", checkErr.Message)
	}
}

func TestDownloadReleaseDirUnderFile(t *testing.T) {
	name := releaseArchiveName("v0.11.3", runtime.GOOS, runtime.GOARCH)

	archive := buildReleaseArchive(t, map[string][]byte{
		"umono":      []byte("binary"),
		"umono.json": []byte("{}"),
	})

	rs := newReleaseServer(t, map[string][]byte{name: archive})
	defer rs.Close()

	rel := releaseOf("v0.11.3", rs, name)

	base := t.TempDir()
	file := filepath.Join(base, "f")
	if err := os.WriteFile(file, []byte("f"), 0o644); err != nil {
		t.Fatalf("write the file: %v", err)
	}

	dir := filepath.Join(file, "d")

	checksums := map[string]string{name: sha256Hex(archive)}

	err := downloadRelease(context.Background(), http.DefaultClient, rel, checksums, dir)
	checkErr := checkError(t, err)

	if checkErr.Kind != UpdateCheckLocalError {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckLocalError)
	}
}

func TestDownloadReleaseNotGzip(t *testing.T) {
	name := releaseArchiveName("v0.11.3", runtime.GOOS, runtime.GOARCH)

	body := []byte("not a gzip archive at all")

	rs := newReleaseServer(t, map[string][]byte{name: body})
	defer rs.Close()

	rel := releaseOf("v0.11.3", rs, name)

	dir := filepath.Join(t.TempDir(), ".update-download")

	checksums := map[string]string{name: sha256Hex(body)}

	err := downloadRelease(context.Background(), http.DefaultClient, rel, checksums, dir)
	checkErr := checkError(t, err)

	if checkErr.Kind != UpdateCheckLocalError {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckLocalError)
	}
}

func TestDownloadReleaseWithoutUmono(t *testing.T) {
	name := releaseArchiveName("v0.11.3", runtime.GOOS, runtime.GOARCH)

	archive := buildReleaseArchive(t, map[string][]byte{
		"umono.json": []byte("{}"),
		"README.md":  []byte("readme"),
	})

	rs := newReleaseServer(t, map[string][]byte{name: archive})
	defer rs.Close()

	rel := releaseOf("v0.11.3", rs, name)

	dir := filepath.Join(t.TempDir(), ".update-download")

	checksums := map[string]string{name: sha256Hex(archive)}

	err := downloadRelease(context.Background(), http.DefaultClient, rel, checksums, dir)
	checkErr := checkError(t, err)

	if checkErr.Kind != UpdateCheckInvalidResponse {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckInvalidResponse)
	}

	if !strings.Contains(checkErr.Message, "has no umono") {
		t.Fatalf("message = %q, want it to mention has no umono", checkErr.Message)
	}
}

func TestDownloadReleaseHTTPError(t *testing.T) {
	name := releaseArchiveName("v0.11.3", runtime.GOOS, runtime.GOARCH)

	rs := newReleaseServer(t, map[string][]byte{})
	defer rs.Close()

	rs.setStatus(name, http.StatusInternalServerError)

	rel := releaseOf("v0.11.3", rs, name)

	dir := filepath.Join(t.TempDir(), ".update-download")

	checksums := map[string]string{name: sha256Hex(nil)}

	err := downloadRelease(context.Background(), http.DefaultClient, rel, checksums, dir)
	checkErr := checkError(t, err)

	if checkErr.Kind != UpdateCheckHTTPError {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckHTTPError)
	}

	if checkErr.Status != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", checkErr.Status, http.StatusInternalServerError)
	}
}

func TestDownloadReleaseTooLarge(t *testing.T) {
	name := releaseArchiveName("v0.11.3", runtime.GOOS, runtime.GOARCH)

	rs := newReleaseServer(t, map[string][]byte{})
	defer rs.Close()

	rs.setHandler(name, func(w http.ResponseWriter, r *http.Request) {
		chunk := make([]byte, 64<<10)
		written := int64(0)
		for written <= MaxArchiveBytes {
			n, err := w.Write(chunk)
			written += int64(n)
			if err != nil {
				return
			}
		}
	})

	rel := releaseOf("v0.11.3", rs, name)

	dir := filepath.Join(t.TempDir(), ".update-download")

	checksums := map[string]string{name: sha256Hex(nil)}

	err := downloadRelease(context.Background(), http.DefaultClient, rel, checksums, dir)
	checkErr := checkError(t, err)

	if checkErr.Kind != UpdateCheckTooLarge {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckTooLarge)
	}

	if !strings.Contains(checkErr.Message, "100 MiB") {
		t.Fatalf("message = %q, want it to mention 100 MiB", checkErr.Message)
	}
}

func TestDownloadReleaseSkipsOutsidePaths(t *testing.T) {
	name := releaseArchiveName("v0.11.3", runtime.GOOS, runtime.GOARCH)

	archive := buildReleaseArchive(t, map[string][]byte{
		"../umono":   []byte("evil"),
		"umono":      []byte("binary"),
		"umono.json": []byte("{}"),
	})

	rs := newReleaseServer(t, map[string][]byte{name: archive})
	defer rs.Close()

	rel := releaseOf("v0.11.3", rs, name)

	base := t.TempDir()
	dir := filepath.Join(base, ".update-download")

	checksums := map[string]string{name: sha256Hex(archive)}

	if err := downloadRelease(context.Background(), http.DefaultClient, rel, checksums, dir); err != nil {
		t.Fatalf("downloadRelease: %v", err)
	}

	if _, err := os.Stat(filepath.Join(base, "umono")); !os.IsNotExist(err) {
		t.Fatalf("a file was written outside the directory: %v", err)
	}

	binary, err := os.ReadFile(filepath.Join(dir, "umono"))
	if err != nil {
		t.Fatalf("read umono: %v", err)
	}
	if string(binary) != "binary" {
		t.Fatalf("umono = %q, want %q", binary, "binary")
	}
}
