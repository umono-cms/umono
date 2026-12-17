package migration

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// nameRegexp matches the name of a migration: the version of the release it
// belongs to, a slash, its number in that release and a kebab-case
// description, as in "v0.12.0/0-favicon". Every number is a decimal integer
// without leading zeros.
var nameRegexp = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)/(0|[1-9][0-9]*)(-[a-z0-9]+)+$`)

// position is the place of a migration in the order, from its name.
type position struct {
	major, minor, patch, number uint64
}

// parsePosition returns the position of the migration with the given name. It
// returns an error when the name is not a valid migration name.
func parsePosition(name string) (position, error) {
	match := nameRegexp.FindStringSubmatch(name)
	if match == nil {
		return position{}, fmt.Errorf("migration name %q is not of the form vX.Y.Z/<number>-<name>", name)
	}

	var p position
	for i, field := range []*uint64{&p.major, &p.minor, &p.patch, &p.number} {
		value, err := strconv.ParseUint(match[i+1], 10, 64)
		if err != nil {
			return position{}, fmt.Errorf("migration name %q: %w", name, err)
		}
		*field = value
	}

	return p, nil
}

// less reports whether p comes before q in the order of the migrations.
func (p position) less(q position) bool {
	if p.major != q.major {
		return p.major < q.major
	}
	if p.minor != q.minor {
		return p.minor < q.minor
	}
	if p.patch != q.patch {
		return p.patch < q.patch
	}
	return p.number < q.number
}

// nameOfFile returns the name of the migration that the file with the given
// base name holds: the base name without its extension and with its first
// underscore replaced by a slash, as in v0.12.0/0-favicon for
// v0.12.0_0-favicon.go.
func nameOfFile(base string) string {
	return strings.Replace(strings.TrimSuffix(base, ".go"), "_", "/", 1)
}

// isMigrationFile reports whether the file with the given base name is a
// migration file: a Go file whose name, without its extension and with its
// first underscore replaced by a slash, is the name of a migration, as in
// v0.12.0_0-favicon.go for the migration v0.12.0/0-favicon. The files of the
// tests are not migration files.
func isMigrationFile(base string) bool {
	if !strings.HasSuffix(base, ".go") || strings.HasSuffix(base, "_test.go") {
		return false
	}

	_, err := parsePosition(nameOfFile(base))
	return err == nil
}
