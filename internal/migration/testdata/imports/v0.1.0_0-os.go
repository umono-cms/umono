package migration

import (
	"database/sql"
	_ "os"
)

func init() {
	register("v0.1.0/0-os", func(tx *sql.Tx) error { return nil })
}
