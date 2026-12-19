package migration

import (
	"database/sql"
	"fmt"
	"strings"
)

// The migration rebuilds every table of v0.10 with the statements of a v0.10
// that was set up from nothing, so that every later migration sees the same
// schema on every site. The schema of a site that v0.10 opened can differ
// from it: the AutoMigrate of v0.9.0 rebuilt the table pages of a site set up
// before v0.9.0 and wrote its statement as CREATE TABLE "pages"  (...), and
// the AutoMigrate of v0.10 wrote the indexes of media and jobs in a different
// order at every setup. The order of the columns can differ from site to
// site, so the values are carried by the names of the columns. The tables and
// their statements are copied from the baseline, because a migration file
// refers to nothing that another file of the package declares.
func init() {
	register("v0.11.0/1-rebuild-tables", func(tx *sql.Tx) error {
		tables := []struct {
			name       string
			create     string
			indexes    []string
			columns    []string
			integerKey bool
		}{
			{
				name:   "components",
				create: "CREATE TABLE `components` (`id` integer PRIMARY KEY AUTOINCREMENT,`name` text,`content` text,`last_modified_at` datetime)",
				indexes: []string{
					"CREATE UNIQUE INDEX `idx_components_name` ON `components`(`name`)",
				},
				columns:    []string{"id", "name", "content", "last_modified_at"},
				integerKey: true,
			},
			{
				name:   "site_contexts",
				create: "CREATE TABLE `site_contexts` (`id` integer PRIMARY KEY AUTOINCREMENT,`key` text NOT NULL,`source` text,`created_at` datetime,`updated_at` datetime)",
				indexes: []string{
					"CREATE UNIQUE INDEX `idx_site_contexts_key` ON `site_contexts`(`key`)",
				},
				columns:    []string{"id", "key", "source", "created_at", "updated_at"},
				integerKey: true,
			},
			{
				name:   "contracts",
				create: "CREATE TABLE `contracts` (`id` integer PRIMARY KEY AUTOINCREMENT,`org` text NOT NULL,`name` text NOT NULL,`major` integer NOT NULL,`minor` integer NOT NULL,`source` text NOT NULL,`checksum` text NOT NULL,`created_at` datetime)",
				indexes: []string{
					"CREATE UNIQUE INDEX `idx_contracts_identity` ON `contracts`(`org`,`name`,`major`,`minor`)",
				},
				columns:    []string{"id", "org", "name", "major", "minor", "source", "checksum", "created_at"},
				integerKey: true,
			},
			{
				name:   "pages",
				create: "CREATE TABLE `pages` (`id` integer PRIMARY KEY AUTOINCREMENT,`name` text,`slug` text,`content` text,`last_modified_at` datetime,`enabled` numeric,`contract_id` integer,`layout_id` text,`system_key` text,CONSTRAINT `fk_pages_contract` FOREIGN KEY (`contract_id`) REFERENCES `contracts`(`id`) ON DELETE RESTRICT ON UPDATE CASCADE)",
				indexes: []string{
					"CREATE UNIQUE INDEX `idx_pages_system_key` ON `pages`(`system_key`)",
					"CREATE INDEX `idx_pages_contract_id` ON `pages`(`contract_id`)",
					"CREATE UNIQUE INDEX `idx_pages_slug` ON `pages`(`slug`)",
				},
				columns:    []string{"id", "name", "slug", "content", "last_modified_at", "enabled", "contract_id", "layout_id", "system_key"},
				integerKey: true,
			},
			{
				name:   "page_diagnostics",
				create: "CREATE TABLE `page_diagnostics` (`id` integer PRIMARY KEY AUTOINCREMENT,`page_id` integer,`code` text,`message` text,`source` text)",
				indexes: []string{
					"CREATE INDEX `idx_page_diagnostics_page_id` ON `page_diagnostics`(`page_id`)",
				},
				columns:    []string{"id", "page_id", "code", "message", "source"},
				integerKey: true,
			},
			{
				name:   "options",
				create: "CREATE TABLE `options` (`id` integer PRIMARY KEY AUTOINCREMENT,`key` text NOT NULL,`value` text)",
				indexes: []string{
					"CREATE UNIQUE INDEX `idx_options_key` ON `options`(`key`)",
				},
				columns:    []string{"id", "key", "value"},
				integerKey: true,
			},
			{
				name:       "favicons",
				create:     "CREATE TABLE `favicons` (`id` integer PRIMARY KEY AUTOINCREMENT,`content` blob NOT NULL,`content_type` text NOT NULL,`sha256` text NOT NULL,`updated_at` datetime)",
				indexes:    []string{},
				columns:    []string{"id", "content", "content_type", "sha256", "updated_at"},
				integerKey: true,
			},
			{
				name:   "storages",
				create: "CREATE TABLE `storages` (`id` text,`name` text NOT NULL,`type` text NOT NULL,`config` json NOT NULL,`created_at` datetime,`updated_at` datetime,PRIMARY KEY (`id`))",
				indexes: []string{
					"CREATE INDEX `idx_storages_type` ON `storages`(`type`)",
				},
				columns:    []string{"id", "name", "type", "config", "created_at", "updated_at"},
				integerKey: false,
			},
			{
				name:   "media",
				create: "CREATE TABLE `media` (`id` text,`storage_id` text NOT NULL,`original_name` text NOT NULL,`path_key` text NOT NULL,`mime_type` text NOT NULL,`size` integer NOT NULL,`metadata` json,`hash` text NOT NULL,`created_at` datetime,`updated_at` datetime,PRIMARY KEY (`id`),CONSTRAINT `fk_media_storage` FOREIGN KEY (`storage_id`) REFERENCES `storages`(`id`) ON DELETE RESTRICT ON UPDATE CASCADE)",
				indexes: []string{
					"CREATE INDEX `idx_media_hash` ON `media`(`hash`)",
					"CREATE INDEX `idx_media_storage_id` ON `media`(`storage_id`)",
				},
				columns:    []string{"id", "storage_id", "original_name", "path_key", "mime_type", "size", "metadata", "hash", "created_at", "updated_at"},
				integerKey: false,
			},
			{
				name:   "media_variants",
				create: "CREATE TABLE `media_variants` (`id` text,`media_id` text NOT NULL,`path_key` text NOT NULL,`size` integer NOT NULL,`mime_type` text NOT NULL,`metadata` json,`created_at` datetime,`updated_at` datetime,PRIMARY KEY (`id`),CONSTRAINT `fk_media_variants` FOREIGN KEY (`media_id`) REFERENCES `media`(`id`) ON DELETE CASCADE ON UPDATE CASCADE)",
				indexes: []string{
					"CREATE INDEX `idx_media_variants_media_id` ON `media_variants`(`media_id`)",
				},
				columns:    []string{"id", "media_id", "path_key", "size", "mime_type", "metadata", "created_at", "updated_at"},
				integerKey: false,
			},
			{
				name:       "secrets",
				create:     "CREATE TABLE `secrets` (`id` text,`ciphertext` blob NOT NULL,PRIMARY KEY (`id`))",
				indexes:    []string{},
				columns:    []string{"id", "ciphertext"},
				integerKey: false,
			},
			{
				name:   "jobs",
				create: "CREATE TABLE `jobs` (`id` text,`type` text NOT NULL,`unique_key` text,`payload` blob NOT NULL,`status` text NOT NULL,`attempts` integer NOT NULL DEFAULT 0,`max_retry` integer NOT NULL DEFAULT 3,`run_at` datetime NOT NULL,`last_error` text,`last_error_at` datetime,`finished_at` datetime,`created_at` datetime,`updated_at` datetime,PRIMARY KEY (`id`))",
				indexes: []string{
					"CREATE INDEX `idx_jobs_run_at` ON `jobs`(`run_at`)",
					"CREATE INDEX `idx_jobs_status` ON `jobs`(`status`)",
					"CREATE UNIQUE INDEX `idx_jobs_unique_key` ON `jobs`(`unique_key`)",
					"CREATE INDEX `idx_jobs_type` ON `jobs`(`type`)",
				},
				columns:    []string{"id", "type", "unique_key", "payload", "status", "attempts", "max_retry", "run_at", "last_error", "last_error_at", "finished_at", "created_at", "updated_at"},
				integerKey: false,
			},
		}

		// The rows of sqlite_sequence are read before the tables are dropped,
		// because dropping a table deletes its row in sqlite_sequence.
		type sequenceRow struct {
			rowid int64
			name  string
			seq   int64
		}
		sequence := []sequenceRow{}
		rows, err := tx.Query("SELECT rowid, name, seq FROM sqlite_sequence ORDER BY rowid")
		if err != nil {
			return fmt.Errorf("read sqlite_sequence: %w", err)
		}
		for rows.Next() {
			var row sequenceRow
			if err := rows.Scan(&row.rowid, &row.name, &row.seq); err != nil {
				rows.Close()
				return fmt.Errorf("read sqlite_sequence: %w", err)
			}
			sequence = append(sequence, row)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("read sqlite_sequence: %w", err)
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("read sqlite_sequence: %w", err)
		}

		// The rows of every table are copied into a temporary table. The
		// columns are carried by name, so that the order of the columns of
		// the new table does not matter. The rowid is carried for the tables
		// whose key is not the rowid, because their rows lose it when the
		// table is dropped.
		for _, table := range tables {
			copied := table.columns
			if !table.integerKey {
				copied = append([]string{"rowid"}, copied...)
			}

			names := make([]string, 0, len(copied))
			sources := make([]string, 0, len(copied))
			for i, column := range copied {
				names = append(names, fmt.Sprintf("c%d", i))
				if column == "rowid" {
					sources = append(sources, "rowid")
				} else {
					sources = append(sources, fmt.Sprintf("`%s`", column))
				}
			}

			create := fmt.Sprintf("CREATE TEMP TABLE `rebuild_%s` (%s)", table.name, strings.Join(names, ","))
			if _, err := tx.Exec(create); err != nil {
				return fmt.Errorf("create the temporary table of %s: %w", table.name, err)
			}

			fill := fmt.Sprintf("INSERT INTO temp.`rebuild_%s` (%s) SELECT %s FROM main.`%s`", table.name, strings.Join(names, ","), strings.Join(sources, ","), table.name)
			if _, err := tx.Exec(fill); err != nil {
				return fmt.Errorf("copy the rows of %s: %w", table.name, err)
			}
		}

		// The tables are dropped, children first, so that the foreign keys
		// of the tables that refer to them do not stop the drop.
		for i := len(tables) - 1; i >= 0; i-- {
			drop := fmt.Sprintf("DROP TABLE main.`%s`", tables[i].name)
			if _, err := tx.Exec(drop); err != nil {
				return fmt.Errorf("drop the table %s: %w", tables[i].name, err)
			}
		}

		// The tables are created again with the statements of the baseline,
		// with their indexes.
		for _, table := range tables {
			if _, err := tx.Exec(table.create); err != nil {
				return fmt.Errorf("create the table %s: %w", table.name, err)
			}
			for _, index := range table.indexes {
				if _, err := tx.Exec(index); err != nil {
					return fmt.Errorf("create the index of %s: %w", table.name, err)
				}
			}
		}

		// The rows of the temporary tables are copied back into the tables
		// and the temporary tables are dropped.
		for _, table := range tables {
			copied := table.columns
			if !table.integerKey {
				copied = append([]string{"rowid"}, copied...)
			}

			targets := make([]string, 0, len(copied))
			for _, column := range copied {
				if column == "rowid" {
					targets = append(targets, "rowid")
					continue
				}
				targets = append(targets, fmt.Sprintf("`%s`", column))
			}

			insert := fmt.Sprintf("INSERT INTO main.`%s` (%s) SELECT * FROM temp.`rebuild_%s`", table.name, strings.Join(targets, ","), table.name)
			if _, err := tx.Exec(insert); err != nil {
				return fmt.Errorf("copy the rows back into %s: %w", table.name, err)
			}

			drop := fmt.Sprintf("DROP TABLE temp.`rebuild_%s`", table.name)
			if _, err := tx.Exec(drop); err != nil {
				return fmt.Errorf("drop the temporary table of %s: %w", table.name, err)
			}
		}

		// sqlite_sequence is put back as it was, because dropping a table
		// deletes its row.
		if _, err := tx.Exec("DELETE FROM sqlite_sequence"); err != nil {
			return fmt.Errorf("empty sqlite_sequence: %w", err)
		}
		for _, row := range sequence {
			insert := "INSERT INTO sqlite_sequence (rowid, name, seq) VALUES (?, ?, ?)"
			if _, err := tx.Exec(insert, row.rowid, row.name, row.seq); err != nil {
				return fmt.Errorf("write the row of %s in sqlite_sequence: %w", row.name, err)
			}
		}

		return nil
	})
}
