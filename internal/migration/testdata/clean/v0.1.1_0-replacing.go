package migration

import "database/sql"

func init() {
	registerReplacing("v0.1.1/0-replacing", "v0.1.0/0-clean", func(tx *sql.Tx) error {
		return nil
	})
}
