package migration

import "database/sql"

// upOtherMigration fills the table of the pages. It refers to the function
// that another migration file of the package declares.
func upOtherMigration(tx *sql.Tx) error {
	_, err := tx.Exec("INSERT INTO pages (name) VALUES (?)", shared())
	return err
}

func init() {
	register("v0.1.0/4-other-migration", upOtherMigration)
}
