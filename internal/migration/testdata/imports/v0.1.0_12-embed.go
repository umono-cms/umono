package migration

import (
	"database/sql"
	_ "embed"
)

// query is the SQL of the migration, embedded from a file.
//
//go:embed v0.1.0_12-embed.sql
var query string

func init() {
	register("v0.1.0/12-embed", func(tx *sql.Tx) error {
		_, err := tx.Exec(query)
		return err
	})
}
