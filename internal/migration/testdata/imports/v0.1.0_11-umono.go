package migration

import (
	"database/sql"
	_ "github.com/umono-cms/umono/internal/models"
)

func init() {
	register("v0.1.0/11-umono", func(tx *sql.Tx) error { return nil })
}
