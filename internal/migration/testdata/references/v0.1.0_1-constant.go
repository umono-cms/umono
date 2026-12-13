package migration

import "database/sql"

// upConstant fills the table of the pages. It refers to the constant that
// another file of the package declares.
func upConstant(tx *sql.Tx) error {
	_, err := tx.Exec("INSERT INTO "+table+" (name) VALUES (?)", "a")
	return err
}

func init() {
	register("v0.1.0/1-constant", upConstant)
}
