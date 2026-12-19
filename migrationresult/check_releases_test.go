//go:build migrationresult

package migrationresult

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/umono-cms/umono/internal/release/releasetag"
)

// shaA is the SHA-256 of the archive of the release v0.10.2 in the tests
// of this file: 64 hexadecimal characters.
const shaA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// shaB is the SHA-256 of the archive of the release v0.10.0 in the tests
// of this file: 64 hexadecimal characters.
const shaB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

// TestReadReleasesSortsByVersion checks that readReleases reads the lines of
// a file of the format of sha256sum and returns the releases sorted by
// version, oldest first, with their tag, SHA-256 and archive.
func TestReadReleasesSortsByVersion(t *testing.T) {
	content := shaA + "  umono_v0.10.2_Linux_x86_64.tar.gz\n" +
		shaB + "  umono_v0.10.0_Linux_x86_64.tar.gz\n" +
		"\n"

	path := filepath.Join(t.TempDir(), "releases.sha256")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("the file %s could not be written: %v", path, err)
	}

	releases, err := readReleases(path)
	if err != nil {
		t.Fatalf("%s could not be read: %v", path, err)
	}

	if len(releases) != 2 {
		t.Fatalf("%s has %d releases, want 2", path, len(releases))
	}

	if releases[0].Tag != "v0.10.0" {
		t.Errorf("the first release is %s, want v0.10.0", releases[0].Tag)
	}
	if releases[1].Tag != "v0.10.2" {
		t.Errorf("the second release is %s, want v0.10.2", releases[1].Tag)
	}

	if releases[0].SHA256 != shaB {
		t.Errorf("the SHA-256 of the release %s is %s, want %s", releases[0].Tag, releases[0].SHA256, shaB)
	}
	if releases[1].SHA256 != shaA {
		t.Errorf("the SHA-256 of the release %s is %s, want %s", releases[1].Tag, releases[1].SHA256, shaA)
	}

	if releases[0].Archive != "umono_v0.10.0_Linux_x86_64.tar.gz" {
		t.Errorf("the archive of the release %s is %s, want umono_v0.10.0_Linux_x86_64.tar.gz", releases[0].Tag, releases[0].Archive)
	}
	if releases[1].Archive != "umono_v0.10.2_Linux_x86_64.tar.gz" {
		t.Errorf("the archive of the release %s is %s, want umono_v0.10.2_Linux_x86_64.tar.gz", releases[1].Tag, releases[1].Archive)
	}
}

// TestReadReleasesRejects checks that readReleases fails with an error that
// names the line of the file when a line is not of the format of sha256sum,
// when the archive of a line is not the linux amd64 archive of a release, and
// when a tag has a second line.
func TestReadReleasesRejects(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{
			name: "one space between the hash and the name",
			content: shaA + "  umono_v0.10.2_Linux_x86_64.tar.gz\n" +
				shaB + " umono_v0.10.0_Linux_x86_64.tar.gz\n",
			want: "line 2",
		},
		{
			name:    "an archive of another platform",
			content: shaB + "  umono_v0.10.0_Darwin_arm64.tar.gz\n",
			want:    "line 1",
		},
		{
			name:    "an archive of a tag that is not a release tag",
			content: shaB + "  umono_v0.10_Linux_x86_64.tar.gz\n",
			want:    "line 1",
		},
		{
			name: "a second line for the same tag",
			content: shaB + "  umono_v0.10.0_Linux_x86_64.tar.gz\n" +
				shaA + "  umono_v0.10.0_Linux_x86_64.tar.gz\n",
			want: "line 2",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "releases.sha256")
			if err := os.WriteFile(path, []byte(test.content), 0o644); err != nil {
				t.Fatalf("the file %s could not be written: %v", path, err)
			}

			releases, err := readReleases(path)
			if err == nil {
				t.Fatalf("%s was read, want an error that names %s", path, test.want)
			}
			if !strings.Contains(err.Error(), test.want) {
				t.Errorf("the error %q does not name %s", err.Error(), test.want)
			}
			if releases != nil {
				t.Errorf("%s returned %d releases, want none", path, len(releases))
			}
		})
	}
}

// TestMissingReleases checks that missingReleases returns the tags of the
// published releases that have no release yet, skips the tags that are
// before the first version and skips the tags that are not release tags.
func TestMissingReleases(t *testing.T) {
	published := []string{"v0.11.0", "v0.10.2", "v0.9.3", "nightly", "v0.10.1"}

	releases := []release{}
	for _, tag := range []string{"v0.10.1", "v0.10.2"} {
		version, err := releasetag.Parse(tag)
		if err != nil {
			t.Fatalf("the tag %s could not be parsed: %v", tag, err)
		}
		releases = append(releases, release{
			Tag:     tag,
			Version: version,
			Archive: "umono_" + tag + "_Linux_x86_64.tar.gz",
			SHA256:  shaA,
		})
	}

	first := releasetag.Version{Major: 0, Minor: 10, Patch: 0}

	missing := missingReleases(published, releases, first)

	want := []string{"v0.11.0"}
	if len(missing) != len(want) {
		t.Fatalf("the missing releases are %v, want %v", missing, want)
	}
	for i, tag := range want {
		if missing[i] != tag {
			t.Errorf("the missing release %d is %s, want %s", i, missing[i], tag)
		}
	}
}

// TestPublishedTags checks that publishedTags lists the pages of the API
// until a page is empty and returns the tags of the releases that are
// neither draft nor prerelease, and that it sends the token as a bearer
// token.
func TestPublishedTags(t *testing.T) {
	pages := map[string]string{
		"1": `[
			{"tag_name": "v0.11.0", "draft": true, "prerelease": false},
			{"tag_name": "v0.10.3-rc.1", "draft": false, "prerelease": true},
			{"tag_name": "v0.10.2", "draft": false, "prerelease": false}
		]`,
		"2": `[
			{"tag_name": "v0.10.1", "draft": false, "prerelease": false}
		]`,
		"3": `[]`,
	}

	var authorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")

		if r.URL.Query().Get("per_page") != "100" {
			t.Errorf("the request for the page %s has the per_page %q, want 100", r.URL.Query().Get("page"), r.URL.Query().Get("per_page"))
		}

		body, ok := pages[r.URL.Query().Get("page")]
		if !ok {
			t.Errorf("the request for the page %s is unexpected", r.URL.Query().Get("page"))
			body = `[]`
		}

		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(body)); err != nil {
			t.Errorf("the body of the page %s could not be written: %v", r.URL.Query().Get("page"), err)
		}
	}))
	defer server.Close()

	ctx := context.Background()

	tags, err := publishedTags(ctx, server.Client(), server.URL+"/releases", "token")
	if err != nil {
		t.Fatalf("the published releases could not be listed: %v", err)
	}

	want := []string{"v0.10.2", "v0.10.1"}
	if len(tags) != len(want) {
		t.Fatalf("the published tags are %v, want %v", tags, want)
	}
	for i, tag := range want {
		if tags[i] != tag {
			t.Errorf("the published tag %d is %s, want %s", i, tags[i], tag)
		}
	}

	if authorization != "Bearer token" {
		t.Errorf("the Authorization header is %q, want %q", authorization, "Bearer token")
	}

	// Without a token, the request has no Authorization header.
	authorization = ""
	if _, err := publishedTags(ctx, server.Client(), server.URL+"/releases", ""); err != nil {
		t.Fatalf("the published releases could not be listed without a token: %v", err)
	}
	if authorization != "" {
		t.Errorf("the Authorization header is %q, want none", authorization)
	}
}

// TestPublishedTagsStatus checks that publishedTags fails with an error
// that names the status of the answer of the API when the API does not
// answer with a status of 200.
func TestPublishedTagsStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()

	tags, err := publishedTags(context.Background(), server.Client(), server.URL+"/releases", "token")
	if err == nil {
		t.Fatalf("the published tags are %v, want an error that names 403", tags)
	}
	if !strings.Contains(err.Error(), "403") {
		t.Errorf("the error %q does not name 403", err.Error())
	}
}
