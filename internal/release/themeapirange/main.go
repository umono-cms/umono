// Command themeapirange checks that a patch release keeps the Theme API range
// of the previous tag of its minor: theme_api_min stays the same and
// theme_api_current does not go down. It reads the umono.json committed at the
// tags with git, in the current directory.
//
// Usage: themeapirange <tag>
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"

	"github.com/umono-cms/umono/internal/release/releasetag"
)

// themeAPIRange is the Theme API range of a release: the oldest and the
// current version of the Theme API it supports.
type themeAPIRange struct {
	min     int
	current int
}

// readRange reads the Theme API range from the umono.json committed at the tag
// in the git repository in dir.
func readRange(dir, tag string) (themeAPIRange, error) {
	out, err := gitOutput(dir, "show", "refs/tags/"+tag+":umono.json")
	if err != nil {
		return themeAPIRange{}, fmt.Errorf("git show %s: %w", tag, err)
	}
	var umono struct {
		ThemeAPIMin     *int `json:"theme_api_min"`
		ThemeAPICurrent *int `json:"theme_api_current"`
	}
	if err := json.Unmarshal(out, &umono); err != nil {
		return themeAPIRange{}, fmt.Errorf("umono.json at %s: %w", tag, err)
	}
	if umono.ThemeAPIMin == nil {
		return themeAPIRange{}, fmt.Errorf("umono.json at %s has no theme_api_min key", tag)
	}
	if umono.ThemeAPICurrent == nil {
		return themeAPIRange{}, fmt.Errorf("umono.json at %s has no theme_api_current key", tag)
	}
	return themeAPIRange{min: *umono.ThemeAPIMin, current: *umono.ThemeAPICurrent}, nil
}

// previousTag returns the tag of the patch release before v in the same minor
// version, from the git repository in dir.
func previousTag(dir string, v releasetag.Version) (string, error) {
	out, err := gitOutput(dir, "tag", "--list", fmt.Sprintf("v%d.%d.*", v.Major, v.Minor))
	if err != nil {
		return "", fmt.Errorf("git tag --list v%d.%d.*: %w", v.Major, v.Minor, err)
	}
	previous := ""
	previousPatch := -1
	for _, line := range strings.Split(string(out), "\n") {
		tag := strings.TrimSpace(line)
		if tag == "" {
			continue
		}
		parsed, err := releasetag.Parse(tag)
		if err != nil {
			continue
		}
		if parsed.Major != v.Major || parsed.Minor != v.Minor || parsed.Patch >= v.Patch {
			continue
		}
		if parsed.Patch > previousPatch {
			previous = tag
			previousPatch = parsed.Patch
		}
	}
	if previous == "" {
		return "", fmt.Errorf("no tag before v%d.%d.%d in v%d.%d", v.Major, v.Minor, v.Patch, v.Major, v.Minor)
	}
	return previous, nil
}

// check checks that the patch release at the tag keeps the Theme API range of
// the previous tag of its minor, in the git repository in dir.
func check(dir, tag string) (string, error) {
	v, err := releasetag.Parse(tag)
	if err != nil {
		return "", err
	}
	if v.Patch == 0 {
		return fmt.Sprintf("%s is not a patch release; there is nothing to compare", tag), nil
	}
	previous, err := previousTag(dir, v)
	if err != nil {
		return "", err
	}
	before, err := readRange(dir, previous)
	if err != nil {
		return "", err
	}
	after, err := readRange(dir, tag)
	if err != nil {
		return "", err
	}
	if before.min != after.min || after.current < before.current {
		return "", fmt.Errorf("%s narrows the Theme API range of %s: %s has theme_api_min %d and theme_api_current %d, %s has theme_api_min %d and theme_api_current %d; a patch release keeps theme_api_min and does not lower theme_api_current",
			tag, previous, previous, before.min, before.current, tag, after.min, after.current)
	}
	return fmt.Sprintf("%s keeps the Theme API range of %s: theme_api_min %d, theme_api_current %d",
		tag, previous, after.min, after.current), nil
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

// main checks the tag in its argument.
func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: themeapirange <tag>")
	}
	tag := os.Args[1]
	result, err := check(".", tag)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result)
}
