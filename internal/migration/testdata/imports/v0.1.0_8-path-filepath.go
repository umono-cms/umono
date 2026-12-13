package migration

import (
	"database/sql"
	_ "path/filepath"
)

func init() {
	register("v0.1.0/8-path-filepath", func(tx *sql.Tx) error { return nil })
}
