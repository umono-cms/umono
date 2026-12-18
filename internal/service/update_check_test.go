package service

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestParseReleaseVersion(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		want   ReleaseVersion
		wantOK bool
	}{
		{
			name:   "plain version",
			input:  "0.11.3",
			want:   ReleaseVersion{Major: 0, Minor: 11, Patch: 3},
			wantOK: true,
		},
		{
			name:   "version with v prefix",
			input:  "v0.11.3",
			want:   ReleaseVersion{Major: 0, Minor: 11, Patch: 3},
			wantOK: true,
		},
		{
			name:   "zero version",
			input:  "0.0.0",
			want:   ReleaseVersion{Major: 0, Minor: 0, Patch: 0},
			wantOK: true,
		},
		{
			name:   "multiple digit numbers",
			input:  "10.20.30",
			want:   ReleaseVersion{Major: 10, Minor: 20, Patch: 30},
			wantOK: true,
		},
		{name: "development build", input: "dev"},
		{name: "empty string", input: ""},
		{name: "missing patch", input: "0.11"},
		{name: "pre-release suffix", input: "0.11.3-rc.1"},
		{name: "build suffix", input: "0.11.3+dirty"},
		{name: "leading zero", input: "v01.2.3"},
		{name: "double v prefix", input: "vv0.11.3"},
		{name: "leading space", input: " 0.11.3"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParseReleaseVersion(tt.input)
			if ok != tt.wantOK {
				t.Fatalf("ParseReleaseVersion(%q) ok = %v, want %v", tt.input, ok, tt.wantOK)
			}
			if ok && got != tt.want {
				t.Fatalf("ParseReleaseVersion(%q) = %+v, want %+v", tt.input, got, tt.want)
			}
		})
	}
}

func TestReleaseVersionString(t *testing.T) {
	version := ReleaseVersion{Major: 0, Minor: 11, Patch: 3}
	if got, want := version.String(), "0.11.3"; got != want {
		t.Fatalf("ReleaseVersion{0, 11, 3}.String() = %q, want %q", got, want)
	}
}

func TestIsDevelopmentBuild(t *testing.T) {
	tests := []struct {
		name    string
		version string
		want    bool
	}{
		{name: "development build", version: "dev", want: true},
		{name: "release version", version: "0.11.3", want: false},
		{name: "release version with v prefix", version: "v0.11.3", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsDevelopmentBuild(tt.version); got != tt.want {
				t.Fatalf("IsDevelopmentBuild(%q) = %v, want %v", tt.version, got, tt.want)
			}
		})
	}
}

func TestUpdateTarget(t *testing.T) {
	installed := ReleaseVersion{Major: 0, Minor: 11, Patch: 2}

	tests := []struct {
		name    string
		found   ReleaseVersion
		patches bool
		minors  bool
		want    bool
	}{
		{
			name:    "newer patch with patches on",
			found:   ReleaseVersion{Major: 0, Minor: 11, Patch: 3},
			patches: true,
			want:    true,
		},
		{
			name:  "newer patch with patches off",
			found: ReleaseVersion{Major: 0, Minor: 11, Patch: 3},
			want:  false,
		},
		{
			name:   "newer minor with minors on",
			found:  ReleaseVersion{Major: 0, Minor: 12, Patch: 0},
			minors: true,
			want:   true,
		},
		{
			name:  "newer minor with minors off",
			found: ReleaseVersion{Major: 0, Minor: 12, Patch: 0},
			want:  false,
		},
		{
			name:    "newer minor with patches on and minors off",
			found:   ReleaseVersion{Major: 0, Minor: 12, Patch: 0},
			patches: true,
			want:    false,
		},
		{
			name:    "newer major with minors and patches on",
			found:   ReleaseVersion{Major: 1, Minor: 0, Patch: 0},
			patches: true,
			minors:  true,
			want:    false,
		},
		{
			name:    "same version",
			found:   ReleaseVersion{Major: 0, Minor: 11, Patch: 2},
			patches: true,
			minors:  true,
			want:    false,
		},
		{
			name:    "older patch",
			found:   ReleaseVersion{Major: 0, Minor: 11, Patch: 1},
			patches: true,
			minors:  true,
			want:    false,
		},
		{
			name:    "older minor",
			found:   ReleaseVersion{Major: 0, Minor: 10, Patch: 9},
			patches: true,
			minors:  true,
			want:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			settings := UpdateSettings{
				AutoApplyPatches: tt.patches,
				AutoApplyMinors:  tt.minors,
			}

			if got := updateTarget(installed, tt.found, settings); got != tt.want {
				t.Fatalf("updateTarget(%+v, %+v, %+v) = %v, want %v", installed, tt.found, settings, got, tt.want)
			}
		})
	}
}

// latestReleaseBody returns a JSON body of exactly size bytes that holds the
// tag v0.11.3. The padding is a "body" field of x characters.
func latestReleaseBody(size int) []byte {
	prefix := `{"tag_name":"v0.11.3","body":"`
	suffix := `"}`
	if size < len(prefix)+len(suffix) {
		panic("the size is too small for the body")
	}

	return []byte(prefix + strings.Repeat("x", size-len(prefix)-len(suffix)) + suffix)
}

func TestFetchLatestReleaseReturnsVersion(t *testing.T) {
	var saved *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		saved = r.Clone(context.Background())
		_, _ = w.Write([]byte(`{"tag_name":"v0.11.3"}`))
	}))
	defer srv.Close()

	release, err := fetchLatestRelease(context.Background(), http.DefaultClient, srv.URL)
	if err != nil {
		t.Fatalf("fetchLatestRelease: %v", err)
	}

	if want := (ReleaseVersion{Major: 0, Minor: 11, Patch: 3}); release.Version != want {
		t.Fatalf("version = %+v, want %+v", release.Version, want)
	}

	if saved == nil {
		t.Fatalf("the server did not get a request")
	}
	if saved.Method != http.MethodGet {
		t.Fatalf("method = %q, want GET", saved.Method)
	}
	if got := saved.Header.Get("User-Agent"); got != "Umono" {
		t.Fatalf("User-Agent = %q, want Umono", got)
	}
	if got := saved.Header.Get("Cookie"); got != "" {
		t.Fatalf("Cookie = %q, want empty", got)
	}
}

func TestFetchLatestReleaseAcceptsBodyOfLimit(t *testing.T) {
	body := latestReleaseBody(MaxLatestReleaseBytes)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	release, err := fetchLatestRelease(context.Background(), http.DefaultClient, srv.URL)
	if err != nil {
		t.Fatalf("fetchLatestRelease: %v", err)
	}

	if want := (ReleaseVersion{Major: 0, Minor: 11, Patch: 3}); release.Version != want {
		t.Fatalf("version = %+v, want %+v", release.Version, want)
	}
}

func TestFetchLatestReleaseRejectsBodyOverLimit(t *testing.T) {
	body := latestReleaseBody(MaxLatestReleaseBytes + 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	_, err := fetchLatestRelease(context.Background(), http.DefaultClient, srv.URL)
	if err == nil {
		t.Fatalf("fetchLatestRelease returned nil, want error")
	}

	var checkErr *UpdateCheckError
	if !errors.As(err, &checkErr) {
		t.Fatalf("err = %v, want an *UpdateCheckError", err)
	}
	if checkErr.Kind != UpdateCheckTooLarge {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckTooLarge)
	}
	if !strings.Contains(checkErr.Message, "1 MiB") {
		t.Fatalf("message = %q, want it to mention 1 MiB", checkErr.Message)
	}
}

func TestFetchLatestReleaseUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()

	_, err := fetchLatestRelease(context.Background(), http.DefaultClient, url)
	if err == nil {
		t.Fatalf("fetchLatestRelease returned nil, want error")
	}

	var checkErr *UpdateCheckError
	if !errors.As(err, &checkErr) {
		t.Fatalf("err = %v, want an *UpdateCheckError", err)
	}
	if checkErr.Kind != UpdateCheckUnreachable {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckUnreachable)
	}
}

func TestFetchLatestReleaseHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	_, err := fetchLatestRelease(context.Background(), http.DefaultClient, srv.URL)
	if err == nil {
		t.Fatalf("fetchLatestRelease returned nil, want error")
	}

	var checkErr *UpdateCheckError
	if !errors.As(err, &checkErr) {
		t.Fatalf("err = %v, want an *UpdateCheckError", err)
	}
	if checkErr.Kind != UpdateCheckHTTPError {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckHTTPError)
	}
	if checkErr.Status != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", checkErr.Status, http.StatusForbidden)
	}
}

func TestFetchLatestReleaseInvalidResponse(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "not json", body: "not json"},
		{name: "tag that is not a version", body: `{"tag_name":"nightly"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			_, err := fetchLatestRelease(context.Background(), http.DefaultClient, srv.URL)
			if err == nil {
				t.Fatalf("fetchLatestRelease returned nil, want error")
			}

			var checkErr *UpdateCheckError
			if !errors.As(err, &checkErr) {
				t.Fatalf("err = %v, want an *UpdateCheckError", err)
			}
			if checkErr.Kind != UpdateCheckInvalidResponse {
				t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckInvalidResponse)
			}
			if checkErr.Message == "" {
				t.Fatalf("message is empty, want a description")
			}
		})
	}
}

func TestLatestReleaseBodyHasExactSize(t *testing.T) {
	for _, size := range []int{MaxLatestReleaseBytes, MaxLatestReleaseBytes + 1} {
		if got := len(latestReleaseBody(size)); got != size {
			t.Fatalf("len(latestReleaseBody(%d)) = %d, want %d", size, got, size)
		}
	}

}

func TestFetchLatestReleaseReturnsTheAssets(t *testing.T) {
	t.Run("with assets", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"tag_name":"v0.11.3","assets":[{"name":"checksums.txt","browser_download_url":"http://example.test/c"}]}`))
		}))
		defer srv.Close()

		release, err := fetchLatestRelease(context.Background(), http.DefaultClient, srv.URL)
		if err != nil {
			t.Fatalf("fetchLatestRelease: %v", err)
		}

		if got, want := release.Tag, "v0.11.3"; got != want {
			t.Fatalf("Tag = %q, want %q", got, want)
		}
		if got, want := release.Assets, map[string]string{"checksums.txt": "http://example.test/c"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("Assets = %v, want %v", got, want)
		}
	})

	t.Run("without assets", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"tag_name":"v0.11.3"}`))
		}))
		defer srv.Close()

		release, err := fetchLatestRelease(context.Background(), http.DefaultClient, srv.URL)
		if err != nil {
			t.Fatalf("fetchLatestRelease: %v", err)
		}

		if release.Assets == nil {
			t.Fatalf("Assets is nil, want an empty map")
		}
		if len(release.Assets) != 0 {
			t.Fatalf("Assets = %v, want an empty map", release.Assets)
		}
	})
}

func TestFetchLimitedAcceptsBodyOfLimit(t *testing.T) {
	body := []byte("0123456789")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	got, err := fetchLimited(context.Background(), http.DefaultClient, srv.URL, "", "x.txt", 10, "10 B")
	if err != nil {
		t.Fatalf("fetchLimited: %v", err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("body = %q, want %q", got, body)
	}
}

func TestFetchLimitedRejectsBodyOverLimit(t *testing.T) {
	body := []byte("01234567890")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	_, err := fetchLimited(context.Background(), http.DefaultClient, srv.URL, "", "x.txt", 10, "10 B")
	if err == nil {
		t.Fatalf("fetchLimited returned nil, want error")
	}

	var checkErr *UpdateCheckError
	if !errors.As(err, &checkErr) {
		t.Fatalf("err = %v, want an *UpdateCheckError", err)
	}
	if checkErr.Kind != UpdateCheckTooLarge {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckTooLarge)
	}
	if got, want := checkErr.Message, "x.txt is larger than its limit of 10 B"; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

func TestFetchLimitedHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	_, err := fetchLimited(context.Background(), http.DefaultClient, srv.URL, "", "x.txt", 10, "10 B")
	if err == nil {
		t.Fatalf("fetchLimited returned nil, want error")
	}

	var checkErr *UpdateCheckError
	if !errors.As(err, &checkErr) {
		t.Fatalf("err = %v, want an *UpdateCheckError", err)
	}
	if checkErr.Kind != UpdateCheckHTTPError {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckHTTPError)
	}
	if checkErr.Status != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", checkErr.Status, http.StatusNotFound)
	}
}

func TestFetchLimitedUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close()

	_, err := fetchLimited(context.Background(), http.DefaultClient, url, "", "x.txt", 10, "10 B")
	if err == nil {
		t.Fatalf("fetchLimited returned nil, want error")
	}

	var checkErr *UpdateCheckError
	if !errors.As(err, &checkErr) {
		t.Fatalf("err = %v, want an *UpdateCheckError", err)
	}
	if checkErr.Kind != UpdateCheckUnreachable {
		t.Fatalf("kind = %q, want %q", checkErr.Kind, UpdateCheckUnreachable)
	}
}
