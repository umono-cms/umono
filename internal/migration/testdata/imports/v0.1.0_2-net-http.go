package migration

import (
	"database/sql"
	_ "net/http"
)

func init() {
	register("v0.1.0/2-net-http", func(tx *sql.Tx) error { return nil })
}
