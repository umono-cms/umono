package migration

import (
	"database/sql"
	_ "io/ioutil"
)

func init() {
	register("v0.1.0/7-io-ioutil", func(tx *sql.Tx) error { return nil })
}
