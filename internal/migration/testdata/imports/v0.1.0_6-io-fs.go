package migration

import (
	"database/sql"
	_ "io/fs"
)

func init() {
	register("v0.1.0/6-io-fs", func(tx *sql.Tx) error { return nil })
}
