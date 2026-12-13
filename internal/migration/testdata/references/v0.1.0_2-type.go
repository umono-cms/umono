package migration

import "database/sql"

// upType fills the table of the pages. It refers to the type that another
// file of the package declares.
func upType(tx *sql.Tx) error {
	item := row{}

	_, err := tx.Exec("INSERT INTO pages (id) VALUES (?)", item)
	return err
}

func init() {
	register("v0.1.0/2-type", upType)
}
