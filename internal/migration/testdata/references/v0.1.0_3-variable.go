package migration

import "database/sql"

// upVariable fills the table of the pages. It refers to the variable that
// another file of the package declares.
func upVariable(tx *sql.Tx) error {
	for _, value := range defaults {
		if _, err := tx.Exec("INSERT INTO pages (name) VALUES (?)", value); err != nil {
			return err
		}
	}

	return nil
}

func init() {
	register("v0.1.0/3-variable", upVariable)
}
