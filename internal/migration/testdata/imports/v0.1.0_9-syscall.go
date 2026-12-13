package migration

import (
	"database/sql"
	_ "syscall"
)

func init() {
	register("v0.1.0/9-syscall", func(tx *sql.Tx) error { return nil })
}
