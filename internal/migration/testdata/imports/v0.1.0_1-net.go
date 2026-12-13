package migration

import (
	"database/sql"
	_ "net"
)

func init() {
	register("v0.1.0/1-net", func(tx *sql.Tx) error { return nil })
}
