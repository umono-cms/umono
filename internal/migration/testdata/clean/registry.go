package migration

import "database/sql"

// register adds a migration that replaces none.
func register(name string, up func(tx *sql.Tx) error) {}

// registerReplacing adds a migration that replaces the published migration
// replaces.
func registerReplacing(name, replaces string, up func(tx *sql.Tx) error) {}
