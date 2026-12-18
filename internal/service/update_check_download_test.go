package service

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/umono-cms/trust"
)

// releaseDownloadOptions holds the changes a fake GitHub serves.
type releaseDownloadOptions struct {
	// withoutAssets holds the names of the files that the release does not
	// list as an asset.
	withoutAssets []string

	// replaced holds the bytes of the files that the server serves instead
	// of the bytes of the release.
	replaced map[string][]byte

	// otherKey signs the checksums.txt with another key.
	otherKey bool

	// trusted is the trusted comment of the signature, "release
	// umono@v0.11.3" outside the tests that change it.
	trusted string

	// binary replaces the umono of the archive when it is not nil.
	binary []byte
}

// releaseDownloadServer is a fake GitHub that serves the release v0.11.3:
// the path "latest" holds the release as JSON, the other paths hold the
// files of the release. It counts the requests of every path.
type releaseDownloadServer struct {
	*httptest.Server

	mu       sync.Mutex
	files    map[string][]byte
	statuses map[string]int
	requests map[string]int
	handlers map[string]http.HandlerFunc

	// withoutAssets holds the names of the files that the release does not
	// list as an asset.
	withoutAssets []string

	// assetURLs holds the urls of the assets, the paths of the server
	// outside the tests that change them.
	assetURLs map[string]string

	archiveName string
	archive     []byte
	checksums   []byte

	// keyID and priv are the key the release is signed with, so that a test
	// can sign another checksums.txt with it.
	keyID [8]byte
	priv  ed25519.PrivateKey
}

// newReleaseDownloadServer starts a fake GitHub for the release v0.11.3. It
// serves the path "latest" with the JSON of the release, the archive of the
// platform, checksums.txt and checksums.txt.minisig. The options change the
// files the server serves and the assets the release lists.
//
// The signature is made with a key of the tests; the verifier of that key is
// returned, so that a service can verify the release.
func newReleaseDownloadServer(t *testing.T, opts releaseDownloadOptions) (*releaseDownloadServer, *trust.ReleaseVerifier) {
	t.Helper()

	keyID, priv, verifier := newReleaseTestKey(t)

	archiveName := releaseArchiveName("v0.11.3", runtime.GOOS, runtime.GOARCH)

	binary := opts.binary
	if binary == nil {
		binary = passingCheckBinary()
	}

	archive := buildReleaseArchive(t, map[string][]byte{
		"umono":      binary,
		"umono.json": []byte("{}"),
	})

	meta := []byte("{}")

	checksums := []byte(sha256Hex(archive) + "  " + archiveName + "\n" + sha256Hex(meta) + "  umono.json\n")

	trusted := opts.trusted
	if trusted == "" {
		trusted = "release umono@v0.11.3"
	}

	signature := signRelease(keyID, priv, checksums, trusted)

	if opts.otherKey {
		otherKeyID, otherPriv, _ := newReleaseTestKey(t)
		signature = signRelease(otherKeyID, otherPriv, checksums, trusted)
	}

	files := map[string][]byte{
		archiveName:             archive,
		"checksums.txt":         checksums,
		"checksums.txt.minisig": signature,
	}

	for name, body := range opts.replaced {
		files[name] = body
	}

	rs := &releaseDownloadServer{
		files:         files,
		statuses:      map[string]int{},
		requests:      map[string]int{},
		handlers:      map[string]http.HandlerFunc{},
		withoutAssets: opts.withoutAssets,
		assetURLs:     map[string]string{},
		archiveName:   archiveName,
		archive:       archive,
		checksums:     checksums,
		keyID:         keyID,
		priv:          priv,
	}

	rs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")

		rs.mu.Lock()
		rs.requests[path]++
		status := rs.statuses[path]
		body, ok := rs.files[path]
		handler := rs.handlers[path]
		rs.mu.Unlock()

		if path == "latest" {
			rs.writeLatest(w)
			return
		}

		if handler != nil {
			handler(w, r)
			return
		}

		if status != 0 {
			w.WriteHeader(status)
			return
		}

		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}

		_, _ = w.Write(body)
	}))

	t.Cleanup(rs.Close)

	return rs, verifier
}

// writeLatest writes the JSON of the release: the tag and the assets that
// point to the files of the server.
func (rs *releaseDownloadServer) writeLatest(w http.ResponseWriter) {
	rs.mu.Lock()
	names := make([]string, 0, len(rs.files))
	for name := range rs.files {
		names = append(names, name)
	}
	withoutAssets := rs.withoutAssets
	assetURLs := rs.assetURLs
	rs.mu.Unlock()

	assets := make([]map[string]string, 0, len(names))
	for _, name := range names {
		if containsString(withoutAssets, name) {
			continue
		}

		url := assetURLs[name]
		if url == "" {
			url = rs.URL + "/" + name
		}

		assets = append(assets, map[string]string{
			"name":                 name,
			"browser_download_url": url,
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

	_, _ = w.Write(body)
}

// containsString reports whether list holds v.
func containsString(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}

	return false
}

// setFile sets the bytes the server serves for path.
func (rs *releaseDownloadServer) setFile(path string, body []byte) {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	rs.files[path] = body
}

// setStatus sets the status the server answers for path.
func (rs *releaseDownloadServer) setStatus(path string, status int) {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	rs.statuses[path] = status
}

// setHandler sets the handler the server calls for path instead of serving
// its files or its status.
func (rs *releaseDownloadServer) setHandler(path string, h http.HandlerFunc) {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	rs.handlers[path] = h
}

// count returns how often the server got a request for path.
func (rs *releaseDownloadServer) count(path string) int {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	return rs.requests[path]
}

// setBinary serves a release whose archive holds binary as umono: it
// rebuilds the archive, checksums.txt and its signature with the key of the
// server.
func (rs *releaseDownloadServer) setBinary(t *testing.T, binary []byte) {
	t.Helper()

	archive := buildReleaseArchive(t, map[string][]byte{
		"umono":      binary,
		"umono.json": []byte("{}"),
	})

	meta := []byte("{}")

	checksums := []byte(sha256Hex(archive) + "  " + rs.archiveName + "\n" + sha256Hex(meta) + "  umono.json\n")

	signature := signRelease(rs.keyID, rs.priv, checksums, "release umono@v0.11.3")

	rs.mu.Lock()
	defer rs.mu.Unlock()

	rs.files[rs.archiveName] = archive
	rs.files["checksums.txt"] = checksums
	rs.files["checksums.txt.minisig"] = signature

	rs.archive = archive
	rs.checksums = checksums
}

// passingCheckBinary returns a check binary that passes: a shell script
// that writes the report of a passed check to stdout.
func passingCheckBinary() []byte {
	report, err := json.Marshal(passingReport())
	if err != nil {
		panic("marshal the report: " + err.Error())
	}

	return []byte("#!/bin/sh\n" + "printf '%s\\n' '" + string(report) + "'\n")
}

// newReleaseDownloadService returns a service that asks the server for the
// release and downloads it into a directory of its own. Its project directory
// holds the files of an installed project: the umono binary and umono.json.
func newReleaseDownloadService(t *testing.T, rs *releaseDownloadServer, verifier *trust.ReleaseVerifier) *UpdateCheckService {
	t.Helper()

	svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
	svc.url = rs.URL + "/latest"
	svc.verifier = verifier
	svc.projectDir = t.TempDir()
	svc.downloadDir = filepath.Join(svc.projectDir, UpdateDownloadDir)

	writeProject(t, svc.projectDir, "old binary", "old json")

	return svc
}

// checkNoDownloadDir fails when the download directory of the service still
// exists.
func checkNoDownloadDir(t *testing.T, svc *UpdateCheckService) {
	t.Helper()

	if _, err := os.Stat(svc.downloadDir); !os.IsNotExist(err) {
		t.Fatalf("the download directory %s exists: %v", svc.downloadDir, err)
	}
}

func TestUpdateCheckRunRoundDownloadsTheRelease(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}
	if got, want := state.Target, "0.11.3"; got != want {
		t.Fatalf("Target = %q, want %q", got, want)
	}
	if got, want := state.UnverifiedRelease, ""; got != want {
		t.Fatalf("UnverifiedRelease = %q, want %q", got, want)
	}
	if got, want := rs.count(rs.archiveName), 1; got != want {
		t.Fatalf("the archive got %d requests, want %d", got, want)
	}
}

func TestUpdateCheckRunRoundWithoutAPatchDownloadsNothing(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	settings := DefaultUpdateSettings()
	settings.AutoApplyPatches = false
	if err := svc.options.SaveUpdateSettings(settings); err != nil {
		t.Fatalf("SaveUpdateSettings: %v", err)
	}

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if got, want := state.Target, ""; got != want {
		t.Fatalf("Target = %q, want %q", got, want)
	}
	if got, want := state.UnverifiedRelease, ""; got != want {
		t.Fatalf("UnverifiedRelease = %q, want %q", got, want)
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
}

func TestUpdateCheckRunRoundWithASignatureOfAnotherKey(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{otherKey: true})

	svc := newReleaseDownloadService(t, rs, verifier)

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}
	if got, want := state.UnverifiedRelease, "0.11.3"; got != want {
		t.Fatalf("UnverifiedRelease = %q, want %q", got, want)
	}
	if got, want := rs.count(rs.archiveName), 0; got != want {
		t.Fatalf("the archive got %d requests, want %d", got, want)
	}
}

func TestUpdateCheckRunRoundWithASignatureOfAnotherRelease(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{trusted: "release umono@v0.11.4"})

	svc := newReleaseDownloadService(t, rs, verifier)

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}
	if got, want := state.UnverifiedRelease, "0.11.3"; got != want {
		t.Fatalf("UnverifiedRelease = %q, want %q", got, want)
	}
	if got, want := rs.count(rs.archiveName), 0; got != want {
		t.Fatalf("the archive got %d requests, want %d", got, want)
	}
}

func TestUpdateCheckRunRoundWithoutASignature(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{
		withoutAssets: []string{"checksums.txt.minisig"},
	})

	svc := newReleaseDownloadService(t, rs, verifier)

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}
	if got, want := state.LastCheck.Error, ""; got != want {
		t.Fatalf("LastCheck.Error = %q, want %q", got, want)
	}
	if got, want := state.UnverifiedRelease, "0.11.3"; got != want {
		t.Fatalf("UnverifiedRelease = %q, want %q", got, want)
	}
}

func TestUpdateCheckRunRoundWithoutChecksums(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{
		withoutAssets: []string{"checksums.txt"},
	})

	svc := newReleaseDownloadService(t, rs, verifier)

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}
	if got, want := state.LastCheck.Error, ""; got != want {
		t.Fatalf("LastCheck.Error = %q, want %q", got, want)
	}
	if got, want := state.UnverifiedRelease, "0.11.3"; got != want {
		t.Fatalf("UnverifiedRelease = %q, want %q", got, want)
	}
}

func TestUpdateCheckRunRoundWithASignatureHTTPError(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {

			rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

			rs.setStatus("checksums.txt.minisig", status)

			svc := newReleaseDownloadService(t, rs, verifier)

			if err := svc.RunRound(context.Background()); err != nil {
				t.Fatalf("RunRound: %v", err)
			}

			checkNoDownloadDir(t, svc)

			state := svc.State()
			if state.LastCheck == nil {
				t.Fatalf("LastCheck is nil, want a round")
			}
			if state.LastCheck.OK {
				t.Fatalf("LastCheck.OK = true, want false")
			}
			if got, want := state.LastCheck.Error, UpdateCheckHTTPError; got != want {
				t.Fatalf("LastCheck.Error = %q, want %q", got, want)
			}
			if got, want := state.LastCheck.Status, status; got != want {
				t.Fatalf("LastCheck.Status = %d, want %d", got, want)
			}
			if got, want := state.UnverifiedRelease, ""; got != want {
				t.Fatalf("UnverifiedRelease = %q, want %q", got, want)
			}
		})
	}
}

func TestUpdateCheckRunRoundWithAnUnreachableSignature(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	// The url of the signature points to a server that is closed.
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closed.URL
	closed.Close()

	rs.assetURLs["checksums.txt.minisig"] = closedURL + "/checksums.txt.minisig"

	svc := newReleaseDownloadService(t, rs, verifier)

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = true, want false")
	}
	if got, want := state.LastCheck.Error, UpdateCheckUnreachable; got != want {
		t.Fatalf("LastCheck.Error = %q, want %q", got, want)
	}
	if got, want := state.UnverifiedRelease, ""; got != want {
		t.Fatalf("UnverifiedRelease = %q, want %q", got, want)
	}
}

func TestUpdateCheckRunRoundTooLarge(t *testing.T) {
	t.Run("the signature", func(t *testing.T) {

		rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

		rs.setHandler("checksums.txt.minisig", func(w http.ResponseWriter, r *http.Request) {
			writeChunks(w, MaxSignatureBytes)
		})

		svc := newReleaseDownloadService(t, rs, verifier)

		if err := svc.RunRound(context.Background()); err != nil {
			t.Fatalf("RunRound: %v", err)
		}

		checkNoDownloadDir(t, svc)

		state := svc.State()
		if state.LastCheck == nil {
			t.Fatalf("LastCheck is nil, want a round")
		}
		if state.LastCheck.OK {
			t.Fatalf("LastCheck.OK = true, want false")
		}
		if got, want := state.LastCheck.Error, UpdateCheckTooLarge; got != want {
			t.Fatalf("LastCheck.Error = %q, want %q", got, want)
		}
		if got, want := rs.count(rs.archiveName), 0; got != want {
			t.Fatalf("the archive got %d requests, want %d", got, want)
		}
	})

	t.Run("the checksums", func(t *testing.T) {

		rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

		rs.setHandler("checksums.txt", func(w http.ResponseWriter, r *http.Request) {
			writeChunks(w, MaxChecksumsBytes)
		})

		svc := newReleaseDownloadService(t, rs, verifier)

		if err := svc.RunRound(context.Background()); err != nil {
			t.Fatalf("RunRound: %v", err)
		}

		checkNoDownloadDir(t, svc)

		state := svc.State()
		if state.LastCheck == nil {
			t.Fatalf("LastCheck is nil, want a round")
		}
		if state.LastCheck.OK {
			t.Fatalf("LastCheck.OK = true, want false")
		}
		if got, want := state.LastCheck.Error, UpdateCheckTooLarge; got != want {
			t.Fatalf("LastCheck.Error = %q, want %q", got, want)
		}
		if got, want := rs.count(rs.archiveName), 0; got != want {
			t.Fatalf("the archive got %d requests, want %d", got, want)
		}
	})

	t.Run("the archive", func(t *testing.T) {

		rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

		rs.setHandler(rs.archiveName, func(w http.ResponseWriter, r *http.Request) {
			writeChunks(w, MaxArchiveBytes)
		})

		svc := newReleaseDownloadService(t, rs, verifier)

		if err := svc.RunRound(context.Background()); err != nil {
			t.Fatalf("RunRound: %v", err)
		}

		checkNoDownloadDir(t, svc)

		state := svc.State()
		if state.LastCheck == nil {
			t.Fatalf("LastCheck is nil, want a round")
		}
		if state.LastCheck.OK {
			t.Fatalf("LastCheck.OK = true, want false")
		}
		if got, want := state.LastCheck.Error, UpdateCheckTooLarge; got != want {
			t.Fatalf("LastCheck.Error = %q, want %q", got, want)
		}
	})
}

// writeChunks writes more than limit bytes to w in chunks of 64 KiB.
func writeChunks(w http.ResponseWriter, limit int64) {
	chunk := make([]byte, 64<<10)
	written := int64(0)
	for written <= limit {
		n, err := w.Write(chunk)
		written += int64(n)
		if err != nil {
			return
		}
	}
}

func TestUpdateCheckRunRoundWithoutTheArchive(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})
	rs.withoutAssets = []string{rs.archiveName}

	svc := newReleaseDownloadService(t, rs, verifier)

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = true, want false")
	}
	if got, want := state.LastCheck.Error, UpdateCheckInvalidResponse; got != want {
		t.Fatalf("LastCheck.Error = %q, want %q", got, want)
	}
}

func TestUpdateCheckRunRoundWithoutAChecksumLineOfTheArchive(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	// The checksums.txt loses the line of the archive and is signed again.
	checksums := []byte(sha256Hex([]byte("{}")) + "  umono.json\n")

	rs.setFile("checksums.txt", checksums)
	rs.setFile("checksums.txt.minisig", signRelease(rs.keyID, rs.priv, checksums, "release umono@v0.11.3"))

	svc := newReleaseDownloadService(t, rs, verifier)

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = true, want false")
	}
	if got, want := state.LastCheck.Error, UpdateCheckInvalidResponse; got != want {
		t.Fatalf("LastCheck.Error = %q, want %q", got, want)
	}
}

func TestUpdateCheckRunRoundWithAWrongChecksumOfTheArchive(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	// The checksums.txt names another hash for the archive and is signed
	// again.
	checksums := []byte(strings.Repeat("a", 64) + "  " + rs.archiveName + "\n" + sha256Hex([]byte("{}")) + "  umono.json\n")

	rs.setFile("checksums.txt", checksums)
	rs.setFile("checksums.txt.minisig", signRelease(rs.keyID, rs.priv, checksums, "release umono@v0.11.3"))

	svc := newReleaseDownloadService(t, rs, verifier)

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = true, want false")
	}
	if got, want := state.LastCheck.Error, UpdateCheckChecksumMismatch; got != want {
		t.Fatalf("LastCheck.Error = %q, want %q", got, want)
	}
}

func TestUpdateCheckRunRoundWithTheDownloadDirUnderAFile(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	base := t.TempDir()
	file := filepath.Join(base, "f")
	if err := os.WriteFile(file, []byte("f"), 0o644); err != nil {
		t.Fatalf("write the file: %v", err)
	}

	svc.downloadDir = filepath.Join(file, UpdateDownloadDir)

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
}

func TestUpdateCheckRunRoundClearsTheUnverifiedRelease(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{otherKey: true})

	svc := newReleaseDownloadService(t, rs, verifier)

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	state := svc.State()
	if got, want := state.UnverifiedRelease, "0.11.3"; got != want {
		t.Fatalf("UnverifiedRelease = %q, want %q", got, want)
	}

	// The same service asks a release that is signed correctly.
	checksums := rs.checksums
	rs.setFile("checksums.txt", checksums)
	rs.setFile("checksums.txt.minisig", signRelease(rs.keyID, rs.priv, checksums, "release umono@v0.11.3"))

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state = svc.State()
	if got, want := state.UnverifiedRelease, ""; got != want {
		t.Fatalf("UnverifiedRelease = %q, want %q", got, want)
	}
}

func TestUpdateCheckRunRoundWithALeftoverDownloadDir(t *testing.T) {
	rs, verifier := newReleaseDownloadServer(t, releaseDownloadOptions{})

	svc := newReleaseDownloadService(t, rs, verifier)

	if err := os.MkdirAll(svc.downloadDir, 0o755); err != nil {
		t.Fatalf("create %s: %v", svc.downloadDir, err)
	}
	if err := os.WriteFile(filepath.Join(svc.downloadDir, "stale"), []byte("stale"), 0o644); err != nil {
		t.Fatalf("write the stale file: %v", err)
	}

	if err := svc.RunRound(context.Background()); err != nil {
		t.Fatalf("RunRound: %v", err)
	}

	checkNoDownloadDir(t, svc)

	state := svc.State()
	if state.LastCheck == nil {
		t.Fatalf("LastCheck is nil, want a round")
	}
	if !state.LastCheck.OK {
		t.Fatalf("LastCheck.OK = false, want true")
	}
	if got, want := state.UnverifiedRelease, ""; got != want {
		t.Fatalf("UnverifiedRelease = %q, want %q", got, want)
	}
}

func TestStartRemovesTheLeftoverDownloadDir(t *testing.T) {
	t.Run("a development build", func(t *testing.T) {
		svc, _, _ := newUpdateCheckTestService(t, "dev")
		svc.downloadDir = filepath.Join(t.TempDir(), UpdateDownloadDir)

		if err := os.MkdirAll(svc.downloadDir, 0o755); err != nil {
			t.Fatalf("create %s: %v", svc.downloadDir, err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		svc.Start(ctx)

		checkNoDownloadDir(t, svc)

		cancel()
	})

	t.Run("the checks are off", func(t *testing.T) {
		svc, _, _ := newUpdateCheckTestService(t, "0.11.2")
		svc.downloadDir = filepath.Join(t.TempDir(), UpdateDownloadDir)

		settings := DefaultUpdateSettings()
		settings.ChecksEnabled = false
		if err := svc.options.SaveUpdateSettings(settings); err != nil {
			t.Fatalf("SaveUpdateSettings: %v", err)
		}

		if err := os.MkdirAll(svc.downloadDir, 0o755); err != nil {
			t.Fatalf("create %s: %v", svc.downloadDir, err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		svc.Start(ctx)

		checkNoDownloadDir(t, svc)

		cancel()
	})
}
