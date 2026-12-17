// Command versioncheck checks that the version in umono.json matches a release
// tag: the tag vX.Y.Z needs the version "X.Y.Z", written without the v. The
// release workflow writes nothing to umono.json, so the version is committed
// before the tag.
//
// Usage: versioncheck <tag> <umono.json>
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"

	"github.com/umono-cms/umono/internal/release/releasetag"
)

// check checks that the version in the umono.json with the content data is the
// version of the tag.
func check(tag string, data []byte) (string, error) {
	v, err := releasetag.Parse(tag)
	if err != nil {
		return "", err
	}
	want := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)

	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return "", fmt.Errorf("umono.json: %w", err)
	}
	raw, ok := object["version"]
	if !ok {
		return "", fmt.Errorf("umono.json has no version key, the tag %s needs the version %q", tag, want)
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("the version in umono.json is %s, not a string: the tag %s needs the version %q", raw, tag, want)
	}
	got, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("the version in umono.json is %s, not a string: the tag %s needs the version %q", raw, tag, want)
	}
	if got != want {
		return "", fmt.Errorf("the version in umono.json is %q, the tag %s needs the version %q", got, tag, want)
	}
	return fmt.Sprintf("umono.json has the version %q of the tag %s", want, tag), nil
}

// main checks the umono.json in its arguments against the tag.
func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: versioncheck <tag> <umono.json>")
	}
	tag, path := os.Args[1], os.Args[2]
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	result, err := check(tag, data)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result)
}
