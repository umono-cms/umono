package service

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/umono-cms/trust"
	"golang.org/x/crypto/blake2b"
)

// newReleaseTestKey returns a minisign key pair of the tests: the key id, the
// ed25519 private key and the verifier of its public key.
func newReleaseTestKey(t *testing.T) (keyID [8]byte, priv ed25519.PrivateKey, verifier *trust.ReleaseVerifier) {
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

	verifier, err = trust.NewReleaseVerifier(base64.StdEncoding.EncodeToString(public))
	if err != nil {
		t.Fatalf("new release verifier: %v", err)
	}

	return keyID, priv, verifier
}

// signRelease returns a checksums.txt.minisig for file with the trusted
// comment trusted, like "release umono@v0.11.3".
func signRelease(keyID [8]byte, priv ed25519.PrivateKey, file []byte, trusted string) []byte {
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

// releaseChecksums is the checksums.txt of the tests: two lines.
func releaseChecksums() []byte {
	hashA := strings.Repeat("a", 64)
	hashB := strings.Repeat("b", 64)

	return []byte(hashA + "  umono_v0.11.3_Linux_x86_64.tar.gz\n" + hashB + "  umono.json\n")
}

// releaseServer is a test server that serves the files of a release and
// counts the requests of each path.
type releaseServer struct {
	*httptest.Server

	mu       sync.Mutex
	files    map[string][]byte
	statuses map[string]int
	requests map[string]int
	handlers map[string]http.HandlerFunc
}

func newReleaseServer(t *testing.T, files map[string][]byte) *releaseServer {
	t.Helper()

	rs := &releaseServer{
		files:    files,
		statuses: map[string]int{},
		requests: map[string]int{},
		handlers: map[string]http.HandlerFunc{},
	}

	rs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")

		rs.mu.Lock()
		rs.requests[path]++
		status := rs.statuses[path]
		body, ok := rs.files[path]
		handler := rs.handlers[path]
		rs.mu.Unlock()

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

	return rs
}

// setStatus sets the status the server answers for path.
func (rs *releaseServer) setStatus(path string, status int) {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	rs.statuses[path] = status
}

// setHandler sets the handler the server calls for path instead of serving
// its files or its status.
func (rs *releaseServer) setHandler(path string, h http.HandlerFunc) {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	rs.handlers[path] = h
}

// count returns how often the server got a request for path.
func (rs *releaseServer) count(path string) int {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	return rs.requests[path]
}

// total returns how many requests the server got.
func (rs *releaseServer) total() int {
	rs.mu.Lock()
	defer rs.mu.Unlock()

	total := 0
	for _, n := range rs.requests {
		total += n
	}

	return total
}

// releaseOf returns a release that lists the files of the server.
func releaseOf(tag string, rs *releaseServer, names ...string) latestRelease {
	assets := make(map[string]string, len(names))
	for _, name := range names {
		assets[name] = rs.URL + "/" + name
	}

	return latestRelease{Tag: tag, Assets: assets}
}

func TestVerifyChecksumsVerifiesSignature(t *testing.T) {
	keyID, priv, verifier := newReleaseTestKey(t)

	checksums := releaseChecksums()
	signature := signRelease(keyID, priv, checksums, "release umono@v0.11.3")

	rs := newReleaseServer(t, map[string][]byte{
		"checksums.txt":         checksums,
		"checksums.txt.minisig": signature,
	})
	defer rs.Close()

	rel := releaseOf("v0.11.3", rs, "checksums.txt", "checksums.txt.minisig")

	sums, err := verifyChecksums(context.Background(), http.DefaultClient, verifier, rel)
	if err != nil {
		t.Fatalf("verifyChecksums: %v", err)
	}

	want := map[string]string{
		"umono_v0.11.3_Linux_x86_64.tar.gz": strings.Repeat("a", 64),
		"umono.json":                        strings.Repeat("b", 64),
	}
	if len(sums) != len(want) {
		t.Fatalf("sums = %v, want %v", sums, want)
	}
	for name, hash := range want {
		if sums[name] != hash {
			t.Fatalf("sums[%q] = %q, want %q", name, sums[name], hash)
		}
	}
}

func TestVerifyChecksumsMissingFile(t *testing.T) {
	keyID, priv, verifier := newReleaseTestKey(t)

	checksums := releaseChecksums()
	signature := signRelease(keyID, priv, checksums, "release umono@v0.11.3")

	tests := []struct {
		name  string
		files map[string][]byte
		names []string
	}{
		{
			name:  "no signature",
			files: map[string][]byte{"checksums.txt": checksums},
			names: []string{"checksums.txt"},
		},
		{
			name: "no checksums",
			files: map[string][]byte{
				"checksums.txt.minisig": signature,
			},
			names: []string{"checksums.txt.minisig"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rs := newReleaseServer(t, tt.files)
			defer rs.Close()

			rel := releaseOf("v0.11.3", rs, tt.names...)

			_, err := verifyChecksums(context.Background(), http.DefaultClient, verifier, rel)
			if err == nil {
				t.Fatalf("verifyChecksums returned nil, want error")
			}

			var unverified *unverifiedReleaseError
			if !errors.As(err, &unverified) {
				t.Fatalf("err = %v, want an *unverifiedReleaseError", err)
			}
			if got := rs.total(); got != 0 {
				t.Fatalf("the server got %d requests, want none", got)
			}
		})
	}
}

func TestVerifyChecksumsWrongTrustedComment(t *testing.T) {
	keyID, priv, verifier := newReleaseTestKey(t)

	checksums := releaseChecksums()
	signature := signRelease(keyID, priv, checksums, "release umono@v0.11.4")

	rs := newReleaseServer(t, map[string][]byte{
		"checksums.txt":         checksums,
		"checksums.txt.minisig": signature,
	})
	defer rs.Close()

	rel := releaseOf("v0.11.3", rs, "checksums.txt", "checksums.txt.minisig")

	_, err := verifyChecksums(context.Background(), http.DefaultClient, verifier, rel)
	if err == nil {
		t.Fatalf("verifyChecksums returned nil, want error")
	}

	var unverified *unverifiedReleaseError
	if !errors.As(err, &unverified) {
		t.Fatalf("err = %v, want an *unverifiedReleaseError", err)
	}
}

func TestVerifyChecksumsOtherKey(t *testing.T) {
	keyID, priv, _ := newReleaseTestKey(t)
	_, _, verifier := newReleaseTestKey(t)

	checksums := releaseChecksums()
	signature := signRelease(keyID, priv, checksums, "release umono@v0.11.3")

	rs := newReleaseServer(t, map[string][]byte{
		"checksums.txt":         checksums,
		"checksums.txt.minisig": signature,
	})
	defer rs.Close()

	rel := releaseOf("v0.11.3", rs, "checksums.txt", "checksums.txt.minisig")

	_, err := verifyChecksums(context.Background(), http.DefaultClient, verifier, rel)
	if err == nil {
		t.Fatalf("verifyChecksums returned nil, want error")
	}

	var unverified *unverifiedReleaseError
	if !errors.As(err, &unverified) {
		t.Fatalf("err = %v, want an *unverifiedReleaseError", err)
	}
}

func TestVerifyChecksumsSignatureHTTPError(t *testing.T) {
	keyID, priv, verifier := newReleaseTestKey(t)

	checksums := releaseChecksums()
	signature := signRelease(keyID, priv, checksums, "release umono@v0.11.3")

	for _, status := range []int{http.StatusNotFound, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			rs := newReleaseServer(t, map[string][]byte{
				"checksums.txt":         checksums,
				"checksums.txt.minisig": signature,
			})
			defer rs.Close()

			rs.setStatus("checksums.txt.minisig", status)

			rel := releaseOf("v0.11.3", rs, "checksums.txt", "checksums.txt.minisig")

			_, err := verifyChecksums(context.Background(), http.DefaultClient, verifier, rel)
			if err == nil {
				t.Fatalf("verifyChecksums returned nil, want error")
			}

			var unverified *unverifiedReleaseError
			if errors.As(err, &unverified) {
				t.Fatalf("err = %v, want an *UpdateCheckError", err)
			}

			var checkErr *UpdateCheckError
			if !errors.As(err, &checkErr) {
				t.Fatalf("err = %v, want an *UpdateCheckError", err)
			}
			if checkErr.Kind != UpdateCheckHTTPError {
				t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckHTTPError)
			}
			if checkErr.Status != status {
				t.Fatalf("status = %d, want %d", checkErr.Status, status)
			}
		})
	}
}

func TestVerifyChecksumsSignatureUnreachable(t *testing.T) {
	keyID, priv, verifier := newReleaseTestKey(t)

	checksums := releaseChecksums()
	signature := signRelease(keyID, priv, checksums, "release umono@v0.11.3")

	rs := newReleaseServer(t, map[string][]byte{
		"checksums.txt":         checksums,
		"checksums.txt.minisig": signature,
	})

	rel := releaseOf("v0.11.3", rs, "checksums.txt", "checksums.txt.minisig")
	rs.Close()

	_, err := verifyChecksums(context.Background(), http.DefaultClient, verifier, rel)
	if err == nil {
		t.Fatalf("verifyChecksums returned nil, want error")
	}

	var unverified *unverifiedReleaseError
	if errors.As(err, &unverified) {
		t.Fatalf("err = %v, want an *UpdateCheckError", err)
	}

	var checkErr *UpdateCheckError
	if !errors.As(err, &checkErr) {
		t.Fatalf("err = %v, want an *UpdateCheckError", err)
	}
	if checkErr.Kind != UpdateCheckUnreachable {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckUnreachable)
	}
}

func TestVerifyChecksumsTooLarge(t *testing.T) {
	keyID, priv, verifier := newReleaseTestKey(t)

	checksums := releaseChecksums()
	signature := signRelease(keyID, priv, checksums, "release umono@v0.11.3")

	t.Run("the signature", func(t *testing.T) {
		big := make([]byte, MaxSignatureBytes+1)
		copy(big, signature)

		rs := newReleaseServer(t, map[string][]byte{
			"checksums.txt":         checksums,
			"checksums.txt.minisig": big,
		})
		defer rs.Close()

		rel := releaseOf("v0.11.3", rs, "checksums.txt", "checksums.txt.minisig")

		_, err := verifyChecksums(context.Background(), http.DefaultClient, verifier, rel)
		if err == nil {
			t.Fatalf("verifyChecksums returned nil, want error")
		}

		var checkErr *UpdateCheckError
		if !errors.As(err, &checkErr) {
			t.Fatalf("err = %v, want an *UpdateCheckError", err)
		}
		if checkErr.Kind != UpdateCheckTooLarge {
			t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckTooLarge)
		}
		if !strings.Contains(checkErr.Message, "checksums.txt.minisig") {
			t.Fatalf("message = %q, want it to mention checksums.txt.minisig", checkErr.Message)
		}
		if !strings.Contains(checkErr.Message, "4 KiB") {
			t.Fatalf("message = %q, want it to mention 4 KiB", checkErr.Message)
		}
	})

	t.Run("the checksums", func(t *testing.T) {
		rs := newReleaseServer(t, map[string][]byte{
			"checksums.txt":         make([]byte, MaxChecksumsBytes+1),
			"checksums.txt.minisig": signature,
		})
		defer rs.Close()

		rel := releaseOf("v0.11.3", rs, "checksums.txt", "checksums.txt.minisig")

		_, err := verifyChecksums(context.Background(), http.DefaultClient, verifier, rel)
		if err == nil {
			t.Fatalf("verifyChecksums returned nil, want error")
		}

		var checkErr *UpdateCheckError
		if !errors.As(err, &checkErr) {
			t.Fatalf("err = %v, want an *UpdateCheckError", err)
		}
		if checkErr.Kind != UpdateCheckTooLarge {
			t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckTooLarge)
		}
		if !strings.Contains(checkErr.Message, "64 KiB") {
			t.Fatalf("message = %q, want it to mention 64 KiB", checkErr.Message)
		}
	})
}

func TestParseChecksums(t *testing.T) {
	hash := strings.Repeat("A", 64)

	data := strings.Join([]string{
		"",
		hash + "  umono_v0.11.3_Linux_x86_64.tar.gz",
		strings.Repeat("a", 63) + "  short.txt",
		hash + "  extra  field.txt",
		"not a hash at all",
	}, "\n")

	sums := parseChecksums([]byte(data))

	if got, want := len(sums), 1; got != want {
		t.Fatalf("len(sums) = %d, want %d: %v", got, want, sums)
	}
	if got, want := sums["umono_v0.11.3_Linux_x86_64.tar.gz"], strings.ToLower(hash); got != want {
		t.Fatalf("sums = %v, want %q", got, want)
	}
}
