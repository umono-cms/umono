package migration

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// cleanTable is the table that the migration creates. It is declared in this
// file, so the migration file refers to nothing that another file declares.
const cleanTable = "pages"

// cleanRow is a row of the table that the migration creates.
type cleanRow struct {
	id        int
	createdAt time.Time
}

// cleanHelper prepares the name of the table that the migration creates.
func cleanHelper(name string) string {
	return strings.ToUpper(name)
}

// cleanUp creates the table of the pages. It imports only the packages of the
// standard library, that a migration file may import.
func cleanUp(tx *sql.Tx) error {
	query := fmt.Sprintf("CREATE TABLE %s (id INTEGER, created_at DATETIME)", cleanHelper(cleanTable))
	row := cleanRow{id: 1, createdAt: time.Now().UTC()}
	query = fmt.Sprintf("%s -- %d", query, row.id)

	if _, err := tx.Exec(query); err != nil {
		return errors.New("create the table of the pages: " + err.Error())
	}

	return nil
}

func init() {
	register("v0.1.0/0-clean", cleanUp)
}
