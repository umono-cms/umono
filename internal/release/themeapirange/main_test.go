package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// release is a release tag of a test repository with the Theme API range
// committed in its umono.json.
type release struct {
	tag     string
	min     int
	current int
}

// newRepo creates an empty git repository in a temporary directory and
// returns the path of the directory.
func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	return dir
}

// git runs git with args in the repository in dir and fails the test if the
// command fails.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	full := append([]string{
		"-c", "user.name=test",
		"-c", "user.email=test@example.com",
		"-c", "commit.gpgsign=false",
		"-c", "tag.gpgsign=false",
	}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// tagRange commits an umono.json with the Theme API range min and current to
// the repository in dir and tags the commit with tag.
func tagRange(t *testing.T, dir, tag string, min, current int) {
	t.Helper()
	content := fmt.Sprintf(`{
  "min_cli_version": "0.4.0",
  "theme_api_current": %d,
  "theme_api_min": %d
}
`, current, min)
	if err := os.WriteFile(filepath.Join(dir, "umono.json"), []byte(content), 0o644); err != nil {
		t.Fatalf("write umono.json: %v", err)
	}
	git(t, dir, "add", "umono.json")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", tag)
	git(t, dir, "tag", tag)
}

// TestCheck checks check on patch, minor and major tags in test repositories:
// it passes when the patch keeps the Theme API range of the previous tag of its
// minor and fails when the range narrows.
func TestCheck(t *testing.T) {
	tests := []struct {
		name     string
		releases []release
		tag      string
		want     string
		wantErr  string
	}{
		{
			name:     "minor",
			releases: []release{{tag: "v0.1.0", min: 1, current: 1}},
			tag:      "v0.1.0",
			want:     "not a patch release",
		},
		{
			name:     "major",
			releases: []release{{tag: "v1.0.0", min: 2, current: 2}},
			tag:      "v1.0.0",
			want:     "not a patch release",
		},
		{
			name: "same range",
			releases: []release{
				{tag: "v0.1.0", min: 1, current: 2},
				{tag: "v0.1.1", min: 1, current: 2},
			},
			tag:  "v0.1.1",
			want: "keeps the Theme API range of v0.1.0",
		},
		{
			name: "current goes up",
			releases: []release{
				{tag: "v0.1.0", min: 1, current: 1},
				{tag: "v0.1.1", min: 1, current: 2},
			},
			tag:  "v0.1.1",
			want: "keeps the Theme API range of v0.1.0",
		},
		{
			name: "min goes up",
			releases: []release{
				{tag: "v0.1.0", min: 1, current: 2},
				{tag: "v0.1.1", min: 2, current: 2},
			},
			tag:     "v0.1.1",
			wantErr: "v0.1.1 narrows the Theme API range of v0.1.0",
		},
		{
			name: "current goes down",
			releases: []release{
				{tag: "v0.1.0", min: 1, current: 2},
				{tag: "v0.1.1", min: 1, current: 1},
			},
			tag:     "v0.1.1",
			wantErr: "v0.1.1 narrows the Theme API range of v0.1.0",
		},
		{
			name: "min goes down",
			releases: []release{
				{tag: "v0.1.0", min: 2, current: 2},
				{tag: "v0.1.1", min: 1, current: 2},
			},
			tag:     "v0.1.1",
			wantErr: "v0.1.1 narrows the Theme API range of v0.1.0",
		},
		{
			name: "previous patch",
			releases: []release{
				{tag: "v0.1.0", min: 1, current: 1},
				{tag: "v0.1.1", min: 1, current: 2},
				{tag: "v0.1.2", min: 1, current: 2},
			},
			tag:  "v0.1.2",
			want: "keeps the Theme API range of v0.1.1",
		},
		{
			name: "gap in patches",
			releases: []release{
				{tag: "v0.1.0", min: 1, current: 2},
				{tag: "v0.1.3", min: 1, current: 2},
			},
			tag:  "v0.1.3",
			want: "keeps the Theme API range of v0.1.0",
		},
		{
			name: "other minors and later patches are not compared",
			releases: []release{
				{tag: "v0.1.0", min: 1, current: 2},
				{tag: "v0.2.0", min: 3, current: 3},
				{tag: "v0.1.1", min: 1, current: 2},
				{tag: "v0.1.2", min: 5, current: 5},
			},
			tag:  "v0.1.1",
			want: "keeps the Theme API range of v0.1.0",
		},
		{
			name:     "no previous tag",
			releases: []release{{tag: "v0.2.1", min: 1, current: 1}},
			tag:      "v0.2.1",
			wantErr:  "no tag before v0.2.1 in v0.2",
		},
		{
			name:     "not a version",
			releases: []release{{tag: "v0.12.0", min: 1, current: 1}},
			tag:      "v0.12.0-rc.1",
			wantErr:  "is not of the form",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := newRepo(t)
			for _, r := range tc.releases {
				tagRange(t, dir, r.tag, r.min, r.current)
			}
			result, err := check(dir, tc.tag)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("check(%q) = %q, want error containing %q", tc.tag, result, tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("check(%q) error = %q, want error containing %q", tc.tag, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("check(%q) error = %v, want nil", tc.tag, err)
			}
			if !strings.Contains(result, tc.want) {
				t.Fatalf("check(%q) = %q, want result containing %q", tc.tag, result, tc.want)
			}
		})
	}
}

// TestCheckWithoutUmonoJSON checks that check fails when the previous tag has
// no umono.json.
func TestCheckWithoutUmonoJSON(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "empty")
	git(t, dir, "tag", "v0.1.0")
	tagRange(t, dir, "v0.1.1", 1, 1)

	_, err := check(dir, "v0.1.1")
	if err == nil {
		t.Fatal("check(\"v0.1.1\") error = nil, want error")
	}
	if !strings.Contains(err.Error(), "v0.1.0") {
		t.Fatalf("check(\"v0.1.1\") error = %q, want error containing %q", err, "v0.1.0")
	}
}

// TestCheckWithoutKey checks that check fails when the umono.json of the
// previous tag has no theme_api_min.
func TestCheckWithoutKey(t *testing.T) {
	dir := newRepo(t)
	content := `{
  "min_cli_version": "0.4.0",
  "theme_api_current": 1
}
`
	if err := os.WriteFile(filepath.Join(dir, "umono.json"), []byte(content), 0o644); err != nil {
		t.Fatalf("write umono.json: %v", err)
	}
	git(t, dir, "add", "umono.json")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "v0.1.0")
	git(t, dir, "tag", "v0.1.0")
	tagRange(t, dir, "v0.1.1", 1, 1)

	_, err := check(dir, "v0.1.1")
	if err == nil {
		t.Fatal("check(\"v0.1.1\") error = nil, want error")
	}
	if !strings.Contains(err.Error(), "v0.1.0") {
		t.Fatalf("check(\"v0.1.1\") error = %q, want error containing %q", err, "v0.1.0")
	}
}
