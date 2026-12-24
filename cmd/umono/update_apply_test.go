package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/umono-cms/trust"
	"github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/credentials"
	"github.com/umono-cms/umono/internal/sqlite"
	"github.com/umono-cms/umono/internal/theme"
	"golang.org/x/crypto/blake2b"
	"gorm.io/gorm"
)

// The environment variables that tell the helper process what it has to do.
const (
	// updateDirEnv names the directory the helper process works in: the
	// project directory of the update.
	updateDirEnv = "UMONO_TEST_UPDATE_DIR"

	// updateURLEnv names the address of the latest release of the fake
	// GitHub.
	updateURLEnv = "UMONO_TEST_UPDATE_URL"

	// updateKeyEnv holds the public key of the release key of the tests.
	updateKeyEnv = "UMONO_TEST_UPDATE_KEY"
)

// TestHelperUpdateProcess runs a Umono that checks for updates and applies
// the release of a fake GitHub. It does nothing when the environment
// variable UMONO_TEST_UPDATE_DIR is not set: the test binary runs it in
// every round, so it must be quiet then.
//
// The test binary is the running Umono: it serves the app, checks for
// updates and replaces itself with the new binary of the release.
func TestHelperUpdateProcess(t *testing.T) {
	dir := os.Getenv(updateDirEnv)
	if dir == "" {
		t.Skip("the environment variable " + updateDirEnv + " is not set")
	}

	t.Chdir(dir)

	for _, kv := range []struct{ key, value string }{
		{credentials.HashedUsernameEnvKey, testAdminUsername},
		{credentials.HashedPasswordEnvKey, testAdminPassword},
	} {
		h, err := credentials.Hash(kv.value)
		if err != nil {
			t.Fatalf("hash %s: %v", kv.key, err)
		}
		t.Setenv(kv.key, credentials.Encode(h))
	}

	t.Setenv("SESSION_DRIVER", "")

	umono.Version = "0.11.2"

	latestReleaseURL = os.Getenv(updateURLEnv)

	verifier, err := trust.NewReleaseVerifier(os.Getenv(updateKeyEnv))
	if err != nil {
		t.Fatalf("new release verifier: %v", err)
	}
	releaseVerifier = verifier

	// The .PID file holds the PID of the process, as umono up writes it.
	if err := os.WriteFile(".PID", []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		t.Fatalf("write .PID: %v", err)
	}

	db, err := gorm.Open(sqlite.Open("umono.db"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	app, err := newApp(db, newTestSecret(t), "", theme.RegistryURL)
	if err != nil {
		t.Fatalf("new app: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	// serveUntilRestart does not return: the update replaces the process
	// with the new binary.
	t.Fatal(serveUntilRestart(newServer("127.0.0.1:0", app), ln, app, db, os.Environ(), func() error { return nil }))
}

// newUpdateTestKey returns a minisign key pair of the tests: the key id,
// the ed25519 private key and the public key as the base64 of the bytes of a
// minisign .pub file.
func newUpdateTestKey(t *testing.T) (keyID [8]byte, priv ed25519.PrivateKey, publicKey string) {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatalf("generate the ed25519 key: %v", err)
	}

	keyID = [8]byte{1, 2, 3, 4, 5, 6, 7, 8}

	public := make([]byte, 0, 2+len(keyID)+len(pub))
	public = append(public, "Ed"...)
	public = append(public, keyID[:]...)
	public = append(public, pub...)

	return keyID, priv, base64.StdEncoding.EncodeToString(public)
}

// signUpdateRelease returns a checksums.txt.minisig for file with the
// trusted comment trusted, like "release umono@v0.11.3".
func signUpdateRelease(keyID [8]byte, priv ed25519.PrivateKey, file []byte, trusted string) []byte {
	hash := blake2b.Sum512(file)
	sig := ed25519.Sign(priv, hash[:])

	raw := make([]byte, 0, 2+len(keyID)+len(sig))
	raw = append(raw, "ED"...)
	raw = append(raw, keyID[:]...)
	raw = append(raw, sig...)

	global := ed25519.Sign(priv, append(append([]byte{}, sig...), trusted...))

	var out strings.Builder
	out.WriteString("untrusted comment: test\n")
	out.WriteString(base64.StdEncoding.EncodeToString(raw) + "\n")
	out.WriteString("trusted comment: " + trusted + "\n")
	out.WriteString(base64.StdEncoding.EncodeToString(global) + "\n")

	return []byte(out.String())
}

// buildUpdateArchive returns a gzip compressed tar archive with a regular
// file entry for each name of files, in sorted order. Every entry has the
// mode 0o755, so that the binary of the release is executable.
func buildUpdateArchive(t *testing.T, files map[string][]byte) []byte {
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
			Mode:     0o755,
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

// updateArchiveName returns the name of the archive of the release for this
// platform, as .goreleaser.yaml names it.
func updateArchiveName() string {
	osName := runtime.GOOS
	switch runtime.GOOS {
	case "linux":
		osName = "Linux"
	case "darwin":
		osName = "Darwin"
	}

	archName := runtime.GOARCH
	if runtime.GOARCH == "amd64" {
		archName = "x86_64"
	}

	return "umono_v0.11.3_" + osName + "_" + archName + ".tar.gz"
}

// updateSHA256Hex returns the SHA-256 of b as lowercase hex.
func updateSHA256Hex(b []byte) string {
	sum := sha256.Sum256(b)

	return hex.EncodeToString(sum[:])
}

// updateBinaryScript returns the new binary of the release: a shell script
// that passes the check and writes the PID of the process that runs it.
func updateBinaryScript(t *testing.T) []byte {
	t.Helper()

	report, err := json.Marshal(map[string]any{
		"version":  "0.11.3",
		"passed":   true,
		"failures": []any{},
	})
	if err != nil {
		t.Fatalf("marshal the report: %v", err)
	}

	return []byte("#!/bin/sh\n" +
		"if [ \"$1\" = check ]; then\n" +
		"  printf '%s\\n' '" + string(report) + "'\n" +
		"  exit 0\n" +
		"fi\n" +
		"echo $$ > exec-pid\n")
}

// TestUpdateReplacesTheProcessWithTheNewBinary: a running Umono applies a
// signed release of a fake GitHub and replaces itself with the new binary,
// keeping its PID.
func TestUpdateReplacesTheProcessWithTheNewBinary(t *testing.T) {
	dir := t.TempDir()

	if err := os.WriteFile(filepath.Join(dir, "umono"), []byte("old binary"), 0o755); err != nil {
		t.Fatalf("write the binary: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "umono.json"), []byte("old json"), 0o644); err != nil {
		t.Fatalf("write umono.json: %v", err)
	}

	keyID, priv, publicKey := newUpdateTestKey(t)

	archiveName := updateArchiveName()

	archive := buildUpdateArchive(t, map[string][]byte{
		"umono":      updateBinaryScript(t),
		"umono.json": []byte("new json"),
	})

	checksums := []byte(updateSHA256Hex(archive) + "  " + archiveName + "\n" +
		updateSHA256Hex([]byte("new json")) + "  umono.json\n")

	signature := signUpdateRelease(keyID, priv, checksums, "release umono@v0.11.3")

	files := map[string][]byte{
		archiveName:             archive,
		"checksums.txt":         checksums,
		"checksums.txt.minisig": signature,
	}

	var server *httptest.Server

	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")

		if path == "latest" {
			assets := make([]map[string]string, 0, len(files))
			names := make([]string, 0, len(files))
			for name := range files {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				assets = append(assets, map[string]string{
					"name":                 name,
					"browser_download_url": server.URL + "/" + name,
				})
			}

			body, err := json.Marshal(map[string]any{
				"tag_name": "v0.11.3",
				"assets":   assets,
			})
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}

			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(body)

			return
		}

		body, ok := files[path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}

		_, _ = w.Write(body)
	}))
	defer server.Close()

	out := &syncBuffer{}

	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperUpdateProcess$")
	cmd.Env = append(os.Environ(),
		updateDirEnv+"="+dir,
		updateURLEnv+"="+server.URL+"/latest",
		updateKeyEnv+"="+publicKey,
	)
	cmd.Stdout = out
	cmd.Stderr = out

	if err := cmd.Start(); err != nil {
		t.Fatalf("start the helper process: %v\n%s", err, out.String())
	}

	pid := cmd.Process.Pid

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the helper process ended with %v, want it to end with the code 0\n%s", err, out.String())
		}
	case <-time.After(60 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatalf("the helper process did not end in 60 seconds\n%s", out.String())
	}

	output := out.String()

	// The new binary ran in the process of the helper process.
	got, err := os.ReadFile(filepath.Join(dir, "exec-pid"))
	if err != nil {
		t.Fatalf("read exec-pid: %v\n%s", err, output)
	}
	if got, want := strings.TrimSpace(string(got)), strconv.Itoa(pid); got != want {
		t.Fatalf("exec-pid holds %q, want %q\n%s", got, want, output)
	}

	// The .PID file still holds the PID of the process.
	got, err = os.ReadFile(filepath.Join(dir, ".PID"))
	if err != nil {
		t.Fatalf("read .PID: %v\n%s", err, output)
	}
	if got, want := strings.TrimSpace(string(got)), strconv.Itoa(pid); got != want {
		t.Fatalf(".PID holds %q, want %q\n%s", got, want, output)
	}

	// The new binary and umono.json are in place, the old ones are kept.
	for _, tt := range []struct{ name, want string }{
		{"umono", string(updateBinaryScript(t))},
		{"umono.previous", "old binary"},
		{"umono.json", "new json"},
		{"umono.json.previous", "old json"},
		{".update-pending", `{"version":"0.11.3"}`},
	} {
		got, err := os.ReadFile(filepath.Join(dir, tt.name))
		if err != nil {
			t.Fatalf("read %s: %v\n%s", tt.name, err, output)
		}
		if string(got) != tt.want {
			t.Fatalf("%s holds %q, want %q\n%s", tt.name, got, tt.want, output)
		}
	}

	// The download directory is gone.
	if _, err := os.Stat(filepath.Join(dir, ".update-download")); !os.IsNotExist(err) {
		t.Fatalf("the download directory exists: %v\n%s", err, output)
	}
}
