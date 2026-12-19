package migration

import (
	"database/sql"
)

// The admin_api_tokens table keeps the tokens of the Admin API: a row for every
// token, with the hash of the token and the scopes that it grants.
func init() {
	register("v0.11.0/3-admin-api-tokens", func(tx *sql.Tx) error {
		_, err := tx.Exec("CREATE TABLE `admin_api_tokens` (`id` integer PRIMARY KEY AUTOINCREMENT,`name` text NOT NULL,`scopes` text NOT NULL,`token_hash` text NOT NULL,`created_at` datetime NOT NULL,`last_used_at` datetime,`expires_at` datetime)")
		if err != nil {
			return err
		}
		_, err = tx.Exec("CREATE UNIQUE INDEX `idx_admin_api_tokens_token_hash` ON `admin_api_tokens`(`token_hash`)")
		return err
	})
}
