package migration

import (
	"database/sql"
	"path"
	"runtime"
)

// A migration is a change to the database between two versions of Umono. Each
// migration is in its own file and registers itself in init().
type migration struct {
	// name is the name of the migration, for example v0.12.0/0-favicon.
	name string
	// replaces is the name of the migration that this one replaces, "" when it
	// replaces none.
	replaces string
	// up applies the change in tx. The runner writes the name to the record in
	// the same transaction.
	up func(tx *sql.Tx) error
	// file is the base name of the file that registered the migration, for the
	// test that checks the file names.
	file string
}

// registered holds the migrations of Umono, in the order of the init functions,
// which has no meaning. The runner sorts them by name.
var registered []migration

// register adds a migration that replaces none. It is called from init() in
// the file of the migration, whose name is the name with "/" replaced by "_"
// and ".go" added, for example v0.12.0_0-favicon.go.
func register(name string, up func(tx *sql.Tx) error) {
	add(name, "", up)
}

// registerReplacing adds a migration that replaces the published migration
// replaces. The new migration runs in the place of the old one in the order,
// and only on databases that did not apply the old one.
func registerReplacing(name, replaces string, up func(tx *sql.Tx) error) {
	add(name, replaces, up)
}

// Replacements returns the migrations of Umono that replace another: the name
// of each such migration mapped to the name of the migration it replaces. The
// release check uses it to see that every replaced migration was published.
// The map is empty, not nil, when no migration replaces another.
func Replacements() map[string]string {
	return replacementsOf(registered)
}

// replacementsOf returns the migrations of the list that replace another: the
// name of each such migration mapped to the name of the migration it replaces.
// The map is empty, not nil, when no migration replaces another.
func replacementsOf(list []migration) map[string]string {
	replacements := make(map[string]string, len(list))
	for _, m := range list {
		if m.replaces == "" {
			continue
		}
		replacements[m.name] = m.replaces
	}

	return replacements
}

// add appends the migration to registered. It takes the file of the migration
// from the caller of its caller.
func add(name, replaces string, up func(tx *sql.Tx) error) {
	_, file, _, ok := runtime.Caller(2)
	if !ok {
		file = ""
	}

	registered = append(registered, migration{
		name:     name,
		replaces: replaces,
		up:       up,
		file:     path.Base(file),
	})
}
