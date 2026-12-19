package migration

import (
	"database/sql"
)

// The applied_updates table keeps the history of the applied updates: a row
// for every update that was confirmed.
func init() {
	register("v0.11.0/2-applied-updates", func(tx *sql.Tx) error {
		_, err := tx.Exec("CREATE TABLE `applied_updates` (`id` integer PRIMARY KEY AUTOINCREMENT,`version` text NOT NULL,`applied_at` datetime NOT NULL)")
		return err
	})
}
