package migration

import (
	"database/sql"
	_ "os/exec"
)

func init() {
	register("v0.1.0/3-os-exec", func(tx *sql.Tx) error { return nil })
}
