// Package releasetag parses the tags of Umono's releases. A release tag is
// vMAJOR.MINOR.PATCH: the numbers have no leading zeros, and the tag has no
// pre-release or build suffix, because the names and the order of the
// migrations come from the version of the release.
package releasetag

import (
	"fmt"
	"regexp"
	"strconv"
)

// tagRegexp matches a release tag of the form vMAJOR.MINOR.PATCH.
var tagRegexp = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// Version is the version of a release, of the form vMAJOR.MINOR.PATCH.
type Version struct {
	Major int
	Minor int
	Patch int
}

// Parse parses a release tag of the form vMAJOR.MINOR.PATCH. It returns an
// error if the tag is not of that form, or if a number of the tag does not fit
// in an int.
func Parse(tag string) (Version, error) {
	match := tagRegexp.FindStringSubmatch(tag)
	if match == nil {
		return Version{}, invalidTagError(tag)
	}

	numbers := make([]int, 3)
	for i, submatch := range match[1:] {
		number, err := strconv.Atoi(submatch)
		if err != nil {
			return Version{}, invalidTagError(tag)
		}
		numbers[i] = number
	}

	return Version{Major: numbers[0], Minor: numbers[1], Patch: numbers[2]}, nil
}

// invalidTagError returns the error for a tag that is not of the form
// vMAJOR.MINOR.PATCH.
func invalidTagError(tag string) error {
	return fmt.Errorf("tag %q is not of the form vMAJOR.MINOR.PATCH: the numbers have no leading zeros and the tag has no pre-release or build suffix, as in v0.11.0", tag)
}
