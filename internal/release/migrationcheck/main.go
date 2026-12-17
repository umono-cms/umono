// Command migrationcheck checks the migrations in umono.json against the
// migrations of the tags, which it reads from the umono.json committed at each
// tag with git. A published migration, one that a tag has, is not removed
// and its hash does not change. A new migration carries the version of the
// release: the version of the tag, the version of the release branch, or a
// version after the highest tag for main. Every replaced migration was
// published. A tag without umono.json, or whose umono.json has no migrations
// key, has no migrations.
//
// Usage: migrationcheck tag <tag> | migrationcheck branch <target branch>
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/umono-cms/umono/internal/migration"
	"github.com/umono-cms/umono/internal/release/releasetag"
)

// tagList is a release tag with the version it stands for and the migrations
// published in it: the name of each migration mapped to its hash.
type tagList struct {
	tag        string
	version    releasetag.Version
	migrations map[string]string
}

// before reports whether the version a comes before the version b: a comes
// first when its major is lower, or when the majors are the same and its
// minor is lower, or when the majors and the minors are the same and its
// patch is lower.
func before(a, b releasetag.Version) bool {
	if a.Major != b.Major {
		return a.Major < b.Major
	}
	if a.Minor != b.Minor {
		return a.Minor < b.Minor
	}
	return a.Patch < b.Patch
}

// readMigrations reads the migrations from the umono.json committed at the tag
// in the git repository in dir. A tag without an umono.json, or whose
// umono.json has no migrations key, has no migrations: the map is empty, not
// nil.
func readMigrations(dir, tag string) (map[string]string, error) {
	out, err := gitOutput(dir, "ls-tree", "--name-only", "refs/tags/"+tag, "--", "umono.json")
	if err != nil {
		return nil, fmt.Errorf("git ls-tree %s: %w", tag, err)
	}
	if strings.TrimSpace(string(out)) == "" {
		return map[string]string{}, nil
	}

	out, err = gitOutput(dir, "show", "refs/tags/"+tag+":umono.json")
	if err != nil {
		return nil, fmt.Errorf("git show %s: %w", tag, err)
	}
	var umono struct {
		Migrations map[string]string `json:"migrations"`
	}
	if err := json.Unmarshal(out, &umono); err != nil {
		return nil, fmt.Errorf("umono.json at %s: %w", tag, err)
	}
	if umono.Migrations == nil {
		return map[string]string{}, nil
	}
	return umono.Migrations, nil
}

// releaseTags returns the release tags of the git repository in dir with the
// version and the migrations of each, sorted by version, oldest first.
func releaseTags(dir string) ([]tagList, error) {
	out, err := gitOutput(dir, "tag", "--list")
	if err != nil {
		return nil, fmt.Errorf("git tag --list: %w", err)
	}

	tags := []tagList{}
	for _, line := range strings.Split(string(out), "\n") {
		tag := strings.TrimSpace(line)
		if tag == "" {
			continue
		}
		version, err := releasetag.Parse(tag)
		if err != nil {
			continue
		}
		migrations, err := readMigrations(dir, tag)
		if err != nil {
			return nil, err
		}
		tags = append(tags, tagList{tag: tag, version: version, migrations: migrations})
	}

	sort.Slice(tags, func(i, j int) bool {
		return before(tags[i].version, tags[j].version)
	})
	return tags, nil
}

// gitOutput runs git with the arguments in the repository in dir and returns
// its standard output. The error of the command has its standard error in it.
func gitOutput(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exitErr.Stderr)))
	}
	return nil, err
}

// targetVersion returns the version every new migration has to carry for the
// target of the check, and whether that version is exact. The version of a tag
// and the version of a release branch are exact, because the release has one
// version. Main has no exact version: a new migration there comes after the
// highest tag.
func targetVersion(kind, name string) (releasetag.Version, bool, error) {
	switch kind {
	case "tag":
		version, err := releasetag.Parse(name)
		if err != nil {
			return releasetag.Version{}, false, err
		}
		return version, true, nil
	case "branch":
		if name == "main" {
			return releasetag.Version{}, false, nil
		}
		if rest, ok := strings.CutPrefix(name, "release/"); ok {
			version, err := releasetag.Parse(rest)
			if err != nil {
				return releasetag.Version{}, false, fmt.Errorf("target branch %s is not of the form release/vX.Y.Z", name)
			}
			return version, true, nil
		}
		return releasetag.Version{}, false, fmt.Errorf("target branch %s is neither main nor release/vX.Y.Z", name)
	}
	return releasetag.Version{}, false, fmt.Errorf("unknown kind %q, want tag or branch", kind)
}

// versionOf returns the version of the migration with the given name, which
// starts with the version of the release the migration belongs to, as in
// v0.12.0/0-favicon.
func versionOf(name string) (releasetag.Version, error) {
	prefix, _, ok := strings.Cut(name, "/")
	if !ok {
		return releasetag.Version{}, fmt.Errorf("migration name %q does not start with a version vX.Y.Z/", name)
	}
	version, err := releasetag.Parse(prefix)
	if err != nil {
		return releasetag.Version{}, fmt.Errorf("migration name %q does not start with a version vX.Y.Z/", name)
	}
	return version, nil
}

// compare compares the migrations of the tags with the current migrations and
// returns the problems it finds: a published migration that is missing or
// that has another hash, a new migration with a wrong version, and a
// replacement of a migration that no tag published. The problems are sorted,
// and there are none when the list is empty.
func compare(tags []tagList, exact bool, want releasetag.Version, current, replacements map[string]string) []string {
	// published holds, for each migration a tag has, the tag that published it
	// first and the hash it had there.
	type publishedMigration struct {
		tag  string
		hash string
	}
	published := map[string]publishedMigration{}

	for _, tag := range tags {
		for name, hash := range tag.migrations {
			if _, ok := published[name]; !ok {
				published[name] = publishedMigration{tag: tag.tag, hash: hash}
			}
		}
	}

	problems := []string{}

	for name, migration := range published {
		hash, ok := current[name]
		if !ok {
			problems = append(problems, fmt.Sprintf("migration %s was published in %s and is missing", name, migration.tag))
			continue
		}
		if hash != migration.hash {
			problems = append(problems, fmt.Sprintf("migration %s was published in %s with the hash %s and has the hash %s now", name, migration.tag, migration.hash, hash))
		}
	}

	for name := range current {
		if _, ok := published[name]; ok {
			continue
		}
		version, err := versionOf(name)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		if exact {
			if version != want {
				problems = append(problems, fmt.Sprintf("new migration %s does not carry the version v%d.%d.%d", name, want.Major, want.Minor, want.Patch))
			}
			continue
		}
		if len(tags) == 0 {
			continue
		}
		highest := tags[len(tags)-1]
		if !before(highest.version, version) {
			problems = append(problems, fmt.Sprintf("new migration %s does not carry a version after the highest tag %s", name, highest.tag))
		}
	}

	for replacing, replaced := range replacements {
		if _, ok := published[replaced]; !ok {
			problems = append(problems, fmt.Sprintf("migration %s replaces %s, which no tag published", replacing, replaced))
		}
	}

	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return problems
}

// check checks the migrations of the tags of the git repository in dir against
// the current migrations and the replacements, for the target of the given kind
// and name. It returns the message of the check, and an error with the
// problems when the migrations break the list of the tags.
func check(dir, kind, name string, current, replacements map[string]string) (string, error) {
	want, exact, err := targetVersion(kind, name)
	if err != nil {
		return "", err
	}

	tags, err := releaseTags(dir)
	if err != nil {
		return "", err
	}

	if kind == "tag" {
		// The list of a tag is compared with the tags that come before
		// it in semver: not with the tag itself, and not with a later
		// tag.
		kept := []tagList{}
		for _, tag := range tags {
			if before(tag.version, want) {
				kept = append(kept, tag)
			}
		}
		tags = kept
	}

	problems := compare(tags, exact, want, current, replacements)
	if len(problems) > 0 {
		return "", fmt.Errorf("the migrations of %s %s break the list of the tags:\n%s", kind, name, strings.Join(problems, "\n"))
	}
	return fmt.Sprintf("the migrations of %s %s keep the list of %d tags", kind, name, len(tags)), nil
}

// main checks the migrations of umono.json in the current directory, and the
// replacements of the registered migrations, against the tags of the git
// repository in the current directory.
func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: migrationcheck tag <tag> | migrationcheck branch <target branch>")
	}
	kind, name := os.Args[1], os.Args[2]

	data, err := os.ReadFile("umono.json")
	if err != nil {
		log.Fatal(err)
	}
	var umono struct {
		Migrations map[string]string `json:"migrations"`
	}
	if err := json.Unmarshal(data, &umono); err != nil {
		log.Fatal(fmt.Errorf("umono.json: %w", err))
	}
	migrations := umono.Migrations
	if migrations == nil {
		migrations = map[string]string{}
	}

	result, err := check(".", kind, name, migrations, migration.Replacements())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result)
}
