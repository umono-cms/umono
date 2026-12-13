package migration

import (
	"C"
	"database/sql"
)

func init() {
	register("v0.1.0/5-cgo", func(tx *sql.Tx) error { return nil })
}
