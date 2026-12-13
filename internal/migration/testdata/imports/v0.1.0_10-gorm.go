package migration

import (
	"database/sql"
	_ "gorm.io/gorm"
)

func init() {
	register("v0.1.0/10-gorm", func(tx *sql.Tx) error { return nil })
}
