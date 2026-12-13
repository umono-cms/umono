package migration

import "database/sql"

// upFunction fills the table of the pages. It refers to the helper function
// that another file of the package declares.
func upFunction(tx *sql.Tx) error {
	_, err := tx.Exec("INSERT INTO pages (name) VALUES (?)", helper())
	return err
}

// shared returns a value that another migration file refers to.
func shared() string {
	return "s"
}

func init() {
	register("v0.1.0/0-function", upFunction)
}
