package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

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

// h returns the hash of 64 copies of the byte c, for the migrations of the
// test repositories.
func h(c byte) string {
	return strings.Repeat(string(c), 64)
}

// tagFile writes the content to the file with the name in the repository in
// dir, commits it and tags the commit with tag.
func tagFile(t *testing.T, dir, tag, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	git(t, dir, "add", name)
	git(t, dir, "commit", "-q", "--allow-empty", "-m", tag)
	git(t, dir, "tag", tag)
}

// tagMigrations commits an umono.json with the migrations to the repository in
// dir and tags the commit with tag.
func tagMigrations(t *testing.T, dir, tag string, migrations map[string]string) {
	t.Helper()
	data, err := json.MarshalIndent(map[string]any{"migrations": migrations}, "", "  ")
	if err != nil {
		t.Fatalf("marshal migrations: %v", err)
	}
	tagFile(t, dir, tag, "umono.json", string(data))
}

// tagWithout commits a README to the repository in dir and tags the commit
// with tag. The tag has no umono.json.
func tagWithout(t *testing.T, dir, tag string) {
	t.Helper()
	tagFile(t, dir, tag, "README.md", "# test\n")
}

// tagWithoutMigrations commits an umono.json without a migrations key to the
// repository in dir and tags the commit with tag. The tag has no migrations.
func tagWithoutMigrations(t *testing.T, dir, tag string) {
	t.Helper()
	tagFile(t, dir, tag, "umono.json", "{\n  \"theme_api_min\": 1\n}\n")
}

// setupRepo creates a git repository with three tags: v0.9.0, without an
// umono.json, v0.10.0, with an umono.json without a migrations key, and
// v0.11.0, with the baseline migration. It returns the path of the directory.
func setupRepo(t *testing.T) string {
	t.Helper()
	dir := newRepo(t)
	tagWithout(t, dir, "v0.9.0")
	tagWithoutMigrations(t, dir, "v0.10.0")
	tagMigrations(t, dir, "v0.11.0", map[string]string{"v0.11.0/0-baseline": h('a')})
	return dir
}

// TestCheck checks check on a branch and on a tag: it passes when the
// migrations keep the list of the tags and fails when a published migration
// is removed or changes, when a new migration does not carry the version of
// the release, and when a replacement replaces a migration that no tag
// published.
func TestCheck(t *testing.T) {
	tests := []struct {
		name         string
		kind         string
		target       string
		current      map[string]string
		replacements map[string]string
		wantErr      string
	}{
		{
			name:    "unchanged list on main",
			kind:    "branch",
			target:  "main",
			current: map[string]string{"v0.11.0/0-baseline": h('a')},
		},
		{
			name:   "new migration after the highest tag",
			kind:   "branch",
			target: "main",
			current: map[string]string{
				"v0.11.0/0-baseline": h('a'),
				"v0.12.0/0-favicon":  h('b'),
			},
		},
		{
			name:   "new migration in a published version",
			kind:   "branch",
			target: "main",
			current: map[string]string{
				"v0.11.0/0-baseline": h('a'),
				"v0.11.0/1-late":     h('b'),
			},
			wantErr: "new migration v0.11.0/1-late does not carry a version after the highest tag v0.11.0",
		},
		{
			name:    "removed migration",
			kind:    "branch",
			target:  "main",
			current: map[string]string{},
			wantErr: "migration v0.11.0/0-baseline was published in v0.11.0 and is missing",
		},
		{
			name:    "changed migration",
			kind:    "branch",
			target:  "main",
			current: map[string]string{"v0.11.0/0-baseline": h('c')},
			wantErr: "has the hash " + h('c'),
		},
		{
			name:   "patch on its release branch",
			kind:   "branch",
			target: "release/v0.11.1",
			current: map[string]string{
				"v0.11.0/0-baseline": h('a'),
				"v0.11.1/0-fix":      h('b'),
			},
		},
		{
			name:   "other version on a release branch",
			kind:   "branch",
			target: "release/v0.11.1",
			current: map[string]string{
				"v0.11.0/0-baseline": h('a'),
				"v0.12.0/0-favicon":  h('b'),
			},
			wantErr: "does not carry the version v0.11.1",
		},
		{
			name:   "tag of the version",
			kind:   "tag",
			target: "v0.12.0",
			current: map[string]string{
				"v0.11.0/0-baseline": h('a'),
				"v0.12.0/0-favicon":  h('b'),
			},
		},
		{
			name:   "tag of another version",
			kind:   "tag",
			target: "v0.12.0",
			current: map[string]string{
				"v0.11.0/0-baseline": h('a'),
				"v0.12.1/0-favicon":  h('b'),
			},
			wantErr: "does not carry the version v0.12.0",
		},
		{
			name:   "replaced migration is published",
			kind:   "branch",
			target: "main",
			current: map[string]string{
				"v0.11.0/0-baseline": h('a'),
				"v0.12.0/0-fix":      h('b'),
			},
			replacements: map[string]string{"v0.12.0/0-fix": "v0.11.0/0-baseline"},
		},
		{
			name:   "replaced migration is not published",
			kind:   "branch",
			target: "main",
			current: map[string]string{
				"v0.11.0/0-baseline": h('a'),
				"v0.12.0/0-x":        h('b'),
				"v0.12.0/1-fix":      h('c'),
			},
			replacements: map[string]string{"v0.12.0/1-fix": "v0.12.0/0-x"},
			wantErr:      "migration v0.12.0/1-fix replaces v0.12.0/0-x, which no tag published",
		},
		{
			name:    "other target branch",
			kind:    "branch",
			target:  "feature/x",
			current: map[string]string{"v0.11.0/0-baseline": h('a')},
			wantErr: "neither main nor release/vX.Y.Z",
		},
		{
			name:    "pre-release tag",
			kind:    "tag",
			target:  "v0.12.0-rc.1",
			current: map[string]string{"v0.11.0/0-baseline": h('a')},
			wantErr: "v0.12.0-rc.1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := setupRepo(t)
			result, err := check(dir, tc.kind, tc.target, tc.current, tc.replacements)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("check(%q, %q) = %q, want error containing %q", tc.kind, tc.target, result, tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("check(%q, %q) error = %q, want error containing %q", tc.kind, tc.target, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("check(%q, %q) error = %v, want nil", tc.kind, tc.target, err)
			}
			if result == "" {
				t.Fatalf("check(%q, %q) = %q, want a result", tc.kind, tc.target, result)
			}
		})
	}
}

// TestCheckIgnoresLaterTags checks that check on a tag ignores the tags that
// come after it.
func TestCheckIgnoresLaterTags(t *testing.T) {
	dir := setupRepo(t)
	tagMigrations(t, dir, "v0.12.0", map[string]string{
		"v0.11.0/0-baseline": h('a'),
		"v0.12.0/0-favicon":  h('b'),
	})

	current := map[string]string{
		"v0.11.0/0-baseline": h('a'),
		"v0.11.1/0-fix":      h('c'),
	}
	result, err := check(dir, "tag", "v0.11.1", current, nil)
	if err != nil {
		t.Fatalf("check(\"tag\", \"v0.11.1\") error = %v, want nil", err)
	}
	if result == "" {
		t.Fatal("check(\"tag\", \"v0.11.1\") = \"\", want a result")
	}
}

// TestCheckWithoutTags checks that check passes in a repository without tags:
// no tag published a migration.
func TestCheckWithoutTags(t *testing.T) {
	dir := newRepo(t)
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "empty")

	current := map[string]string{"v0.11.0/0-baseline": h('a')}
	result, err := check(dir, "branch", "main", current, nil)
	if err != nil {
		t.Fatalf("check(\"branch\", \"main\") error = %v, want nil", err)
	}
	if result == "" {
		t.Fatal("check(\"branch\", \"main\") = \"\", want a result")
	}
}
