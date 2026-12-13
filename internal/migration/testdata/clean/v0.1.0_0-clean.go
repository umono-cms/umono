package migration

import (
	"database/sql"
	"fmt"
	"strings"
)

// cleanTable is the table that the migration creates. It is declared in this
// file, so the migration file refers to nothing that another file declares.
const cleanTable = "pages"

// cleanRow is a row of the table that the migration creates.
type cleanRow struct {
	id int
}

// cleanHelper prepares the name of the table that the migration creates.
func cleanHelper(name string) string {
	return strings.ToUpper(name)
}

// cleanUp creates the table of the pages.
func cleanUp(tx *sql.Tx) error {
	query := fmt.Sprintf("CREATE TABLE %s (id INTEGER)", cleanHelper(cleanTable))
	row := cleanRow{id: 1}
	query = fmt.Sprintf("%s -- %d", query, row.id)

	_, err := tx.Exec(query)
	return err
}

func init() {
	register("v0.1.0/0-clean", cleanUp)
}
