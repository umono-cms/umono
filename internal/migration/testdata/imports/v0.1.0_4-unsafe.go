package migration

import (
	"database/sql"
	_ "unsafe"
)

func init() {
	register("v0.1.0/4-unsafe", func(tx *sql.Tx) error { return nil })
}
