// Command tagcheck checks that a tag is a release tag of the form
// vMAJOR.MINOR.PATCH, without leading zeros and without a pre-release or
// build suffix. Umono uses no pre-release tags: the names and the order of
// the migrations come from the version of the release.
//
// Usage: tagcheck <tag>
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/umono-cms/umono/internal/release/releasetag"
)

// check checks that the tag is a release tag of the form vMAJOR.MINOR.PATCH.
func check(tag string) (string, error) {
	if _, err := releasetag.Parse(tag); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s is a release tag of the form vMAJOR.MINOR.PATCH", tag), nil
}

// main checks the tag in its argument.
func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: tagcheck <tag>")
	}
	tag := os.Args[1]
	result, err := check(tag)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result)
}
