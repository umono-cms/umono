//go:build migrationresult

// Package migrationresult compares an upgraded site with a site set up from
// nothing (Migration, Result Comparison). Path A sets up the binary of this
// commit from nothing, in an empty directory or on a fixture. Path B starts
// a published release on the same start, then replaces it with the binary
// of this commit. The directories of the two paths must be the same: a
// migration that an older release applied must leave the state that the
// binary of this commit leaves, whatever SQLite driver and Go each binary
// was built with.
//
// The comparison needs the network and is slower than the unit tests, so it
// has a build tag and is not part of go test ./...:
//
//	go test -tags migrationresult ./migrationresult/
package migrationresult

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/release/releasetag"
)

// releasesFile is the file with the SHA-256 of the linux x86_64 archive of
// every published release from v0.10.0 on. The releases before v0.10.0 are
// no start, because v0.11 opens only databases of v0.10.
const releasesFile = "releases.sha256"

// fixturesDir is the directory with the fixtures the comparison starts from:
// every subdirectory of it is a fixture.
const fixturesDir = "testdata/fixtures"

// releasesAPI is the URL of the API that lists the releases of the
// repository.
const releasesAPI = "https://api.github.com/repos/umono-cms/umono/releases"

// downloadBaseURL is the URL of the pages with the archives of the releases.
const downloadBaseURL = "https://github.com/umono-cms/umono/releases/download"

// firstStart is the first version the comparison starts from: the releases
// before it are no start, because v0.11 opens only databases of v0.10.
var firstStart = releasetag.Version{Major: 0, Minor: 10, Patch: 0}

// fixture is a start of the comparison: a directory with the state that the
// binary of a release left, the name of the start and the version of the
// release that set it up.
type fixture struct {
	Name    string
	Dir     string
	Version releasetag.Version
}

// readFixtures reads the fixtures in the directory with the given path dir.
// Every subdirectory of dir is a fixture, named "<tag>-<name>", where the tag
// is the text before the first "-" and is the tag of the release whose
// binary set the fixture up. A subdirectory with another name is an error.
// The regular files of dir are skipped: they hold the SQL that filled a
// fixture. The Dir of a fixture is the absolute path of its directory.
func readFixtures(dir string) ([]fixture, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}

	fixtures := []fixture{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		name := entry.Name()
		tag, _, found := strings.Cut(name, "-")
		if !found {
			return nil, fmt.Errorf("the fixture %s of %s has no tag: the name of a fixture is <tag>-<name>", name, abs)
		}

		version, err := releasetag.Parse(tag)
		if err != nil {
			return nil, fmt.Errorf("the fixture %s of %s: %w", name, abs, err)
		}

		fixtures = append(fixtures, fixture{
			Name:    name,
			Dir:     filepath.Join(abs, name),
			Version: version,
		})
	}

	return fixtures, nil
}

// TestMigrationResults compares the state of a site that was upgraded from a
// published release with the state of a site that the binary of this commit
// set up from nothing. The two states must be the same.
func TestMigrationResults(t *testing.T) {
	ctx := t.Context()
	tmp := t.TempDir()
	client := &http.Client{Timeout: 2 * time.Minute}

	// The binary of this commit is a development build: its update checks
	// are off and it does not reach the network. The version of the binary
	// is not part of the data of the comparison.
	build := exec.CommandContext(ctx, "go", "build", "-o", filepath.Join(tmp, "umono"), "./cmd/umono")
	build.Dir = ".."
	output, err := build.CombinedOutput()
	if err != nil {
		t.Fatalf("go build of the binary of this commit failed: %v\n%s", err, output)
	}
	commit := filepath.Join(tmp, "umono")

	releases, err := readReleases(releasesFile)
	if err != nil {
		t.Fatalf("%s could not be read: %v", releasesFile, err)
	}
	for _, r := range releases {
		if versionLess(r.Version, firstStart) {
			t.Fatalf("the release %s of %s is before the first start %d.%d.%d: the releases before v0.10.0 are no start, because v0.11 opens only databases of v0.10", r.Tag, releasesFile, firstStart.Major, firstStart.Minor, firstStart.Patch)
		}
	}

	published, err := publishedTags(ctx, client, releasesAPI, os.Getenv("GITHUB_TOKEN"))
	if err != nil {
		t.Fatalf("the published releases could not be listed: %v", err)
	}

	// A line of the file of the releases that is not enforced would be
	// forgotten, and the driver of that release would never be tested. The
	// line is added by a PR after the release is published, because the
	// archive of a draft release is not public, and main is red until then
	// (decision 9). The drafts are not listed, so the tag of a release that
	// is being opened does not fail its own release.
	missing := missingReleases(published, releases, firstStart)
	if len(missing) > 0 {
		t.Fatalf("%s has no line for the published releases %s: add the SHA-256 of their linux x86_64 archive", releasesFile, strings.Join(missing, ", "))
	}

	binaries := map[string]string{}
	for _, r := range releases {
		binary, err := downloadRelease(ctx, client, downloadBaseURL, r, filepath.Join(tmp, "releases"))
		if err != nil {
			t.Fatalf("the release %s could not be downloaded: %v", r.Tag, err)
		}
		binaries[r.Tag] = binary
	}

	fixtures, err := readFixtures(fixturesDir)
	if err != nil {
		t.Fatalf("the fixtures could not be read: %v", err)
	}

	// The starts of the comparison: the empty directory with every release,
	// and every fixture with the releases that are not before its version
	// (decision 12).
	type start struct {
		name      string
		dir       string
		fixtureDB string
		releases  []release
	}

	starts := []start{{
		name:     "empty",
		releases: releases,
	}}
	for _, f := range fixtures {
		s := start{
			name:      f.Name,
			dir:       f.Dir,
			fixtureDB: filepath.Join(f.Dir, "umono.db"),
		}
		for _, r := range releases {
			if versionLess(r.Version, f.Version) {
				continue
			}
			s.releases = append(s.releases, r)
		}
		starts = append(starts, s)
	}

	// The runs are sequential: they start a server, and they need the ports
	// and the CPU of the machine.
	for _, s := range starts {
		t.Run(s.name, func(t *testing.T) {
			base := filepath.Join(tmp, s.name)

			prepare := func(dir string) {
				t.Helper()
				if s.dir == "" {
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatalf("the directory %s could not be made: %v", dir, err)
					}
				} else if err := copyDir(s.dir, dir); err != nil {
					t.Fatalf("the fixture %s could not be copied to %s: %v", s.dir, dir, err)
				}
				if err := writeEnv(dir); err != nil {
					t.Fatalf("the .env file of %s could not be written: %v", dir, err)
				}
			}

			// Path A: the binary of this commit sets the site up from
			// nothing, on the same start.
			dirA := filepath.Join(base, "A")
			prepare(dirA)
			if err := runUmono(commit, dirA, base+"-A.log"); err != nil {
				t.Fatalf("the binary of this commit did not run in %s: %v", dirA, err)
			}
			want, err := snapshot(dirA, s.fixtureDB)
			if err != nil {
				t.Fatalf("the snapshot of %s could not be taken: %v", dirA, err)
			}

			// The binary of this commit does not back up an empty
			// database, so path A has no backup of the database. The
			// starts that come from a fixture have one on both paths.
			if s.dir == "" {
				if _, found := withoutBackup(want); found {
					t.Errorf("path A, which set this commit up from nothing, has the backup %s of the database: the binary of this commit does not back up an empty database", backupLine)
				}
			}

			for _, r := range s.releases {
				t.Run(r.Tag, func(t *testing.T) {
					// Path B: the release sets the site up on the same
					// start, and the binary of this commit replaces it.
					dirB := filepath.Join(base, r.Tag)
					prepare(dirB)
					if err := runUmono(binaries[r.Tag], dirB, base+"-"+r.Tag+".log"); err != nil {
						t.Fatalf("the release %s did not run in %s: %v", r.Tag, dirB, err)
					}

					// The record of the applied migrations tells
					// whether the binary of this commit has a
					// migration to apply. The start from an empty
					// directory is the only one whose two paths
					// differ in the backup of the database, so it is
					// the only one that reads the record.
					var before []string
					if s.dir == "" {
						names, err := appliedMigrations(filepath.Join(dirB, "umono.db"))
						if err != nil {
							t.Fatalf("the migrations that the release %s applied in %s could not be read: %v", r.Tag, dirB, err)
						}
						before = names
					}

					if err := runUmono(commit, dirB, base+"-"+r.Tag+".log"); err != nil {
						t.Fatalf("the binary of this commit did not run in %s: %v", dirB, err)
					}
					got, err := snapshot(dirB, s.fixtureDB)
					if err != nil {
						t.Fatalf("the snapshot of %s could not be taken: %v", dirB, err)
					}

					if s.dir == "" {
						after, err := appliedMigrations(filepath.Join(dirB, "umono.db"))
						if err != nil {
							t.Fatalf("the migrations that the binary of this commit applied in %s could not be read: %v", dirB, err)
						}

						// The backup of the database is the one
						// thing that the two paths of the start
						// from an empty directory do not have in
						// common: every path has its own
						// expectation.
						_, found := withoutBackup(got)
						if expected := backupExpected(r.Version, before, after); found != expected {
							t.Errorf("path B, which started with %s and then ran this commit, has the backup of the database: %v, want %v", r.Tag, found, expected)
						}

						// The backup is left out of the comparison.
						wantLines, _ := withoutBackup(want)
						gotLines, _ := withoutBackup(got)
						if report := compareSnapshots(wantLines, gotLines); report != "" {
							t.Errorf("path B, which started with %s and then ran this commit, differs from path A, which set this commit up from nothing, without the backup of the database (A is path A, B is path B):\n%s", r.Tag, report)
						}
						return
					}

					if report := compareSnapshots(want, got); report != "" {
						t.Errorf("path B, which started with %s and then ran this commit, differs from path A, which set this commit up from nothing (A is path A, B is path B):\n%s", r.Tag, report)
					}
				})
			}
		})
	}
}
