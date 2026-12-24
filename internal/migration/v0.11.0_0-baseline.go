package migration

import (
	"database/sql"
	"time"
)

// The baseline sets up the state of a database that v0.10 set up from
// nothing: its schema, the 404 system page and the two options that record
// that the migration of the global parameter lines and the first fill of the
// page diagnostics ran. A database of v0.10 is already in this state, so the
// runtime only records the baseline there.
func init() {
	register("v0.11.0/0-baseline", func(tx *sql.Tx) error {
		// The statements that GORM wrote to the sqlite_master of an empty
		// database at the start of the v0.10.0 release binary, in their order.
		schema := []string{
			"CREATE TABLE `components` (`id` integer PRIMARY KEY AUTOINCREMENT,`name` text,`content` text,`last_modified_at` datetime)",
			"CREATE UNIQUE INDEX `idx_components_name` ON `components`(`name`)",
			"CREATE TABLE `site_contexts` (`id` integer PRIMARY KEY AUTOINCREMENT,`key` text NOT NULL,`source` text,`created_at` datetime,`updated_at` datetime)",
			"CREATE UNIQUE INDEX `idx_site_contexts_key` ON `site_contexts`(`key`)",
			"CREATE TABLE `contracts` (`id` integer PRIMARY KEY AUTOINCREMENT,`org` text NOT NULL,`name` text NOT NULL,`major` integer NOT NULL,`minor` integer NOT NULL,`source` text NOT NULL,`checksum` text NOT NULL,`created_at` datetime)",
			"CREATE UNIQUE INDEX `idx_contracts_identity` ON `contracts`(`org`,`name`,`major`,`minor`)",
			"CREATE TABLE `pages` (`id` integer PRIMARY KEY AUTOINCREMENT,`name` text,`slug` text,`content` text,`last_modified_at` datetime,`enabled` numeric,`contract_id` integer,`layout_id` text,`system_key` text,CONSTRAINT `fk_pages_contract` FOREIGN KEY (`contract_id`) REFERENCES `contracts`(`id`) ON DELETE RESTRICT ON UPDATE CASCADE)",
			"CREATE UNIQUE INDEX `idx_pages_system_key` ON `pages`(`system_key`)",
			"CREATE INDEX `idx_pages_contract_id` ON `pages`(`contract_id`)",
			"CREATE UNIQUE INDEX `idx_pages_slug` ON `pages`(`slug`)",
			"CREATE TABLE `page_diagnostics` (`id` integer PRIMARY KEY AUTOINCREMENT,`page_id` integer,`code` text,`message` text,`source` text)",
			"CREATE INDEX `idx_page_diagnostics_page_id` ON `page_diagnostics`(`page_id`)",
			"CREATE TABLE `options` (`id` integer PRIMARY KEY AUTOINCREMENT,`key` text NOT NULL,`value` text)",
			"CREATE UNIQUE INDEX `idx_options_key` ON `options`(`key`)",
			"CREATE TABLE `favicons` (`id` integer PRIMARY KEY AUTOINCREMENT,`content` blob NOT NULL,`content_type` text NOT NULL,`sha256` text NOT NULL,`updated_at` datetime)",
			"CREATE TABLE `storages` (`id` text,`name` text NOT NULL,`type` text NOT NULL,`config` json NOT NULL,`created_at` datetime,`updated_at` datetime,PRIMARY KEY (`id`))",
			"CREATE INDEX `idx_storages_type` ON `storages`(`type`)",
			"CREATE TABLE `media` (`id` text,`storage_id` text NOT NULL,`original_name` text NOT NULL,`path_key` text NOT NULL,`mime_type` text NOT NULL,`size` integer NOT NULL,`metadata` json,`hash` text NOT NULL,`created_at` datetime,`updated_at` datetime,PRIMARY KEY (`id`),CONSTRAINT `fk_media_storage` FOREIGN KEY (`storage_id`) REFERENCES `storages`(`id`) ON DELETE RESTRICT ON UPDATE CASCADE)",
			"CREATE INDEX `idx_media_hash` ON `media`(`hash`)",
			"CREATE INDEX `idx_media_storage_id` ON `media`(`storage_id`)",
			"CREATE TABLE `media_variants` (`id` text,`media_id` text NOT NULL,`path_key` text NOT NULL,`size` integer NOT NULL,`mime_type` text NOT NULL,`metadata` json,`created_at` datetime,`updated_at` datetime,PRIMARY KEY (`id`),CONSTRAINT `fk_media_variants` FOREIGN KEY (`media_id`) REFERENCES `media`(`id`) ON DELETE CASCADE ON UPDATE CASCADE)",
			"CREATE INDEX `idx_media_variants_media_id` ON `media_variants`(`media_id`)",
			"CREATE TABLE `secrets` (`id` text,`ciphertext` blob NOT NULL,PRIMARY KEY (`id`))",
			"CREATE TABLE `jobs` (`id` text,`type` text NOT NULL,`unique_key` text,`payload` blob NOT NULL,`status` text NOT NULL,`attempts` integer NOT NULL DEFAULT 0,`max_retry` integer NOT NULL DEFAULT 3,`run_at` datetime NOT NULL,`last_error` text,`last_error_at` datetime,`finished_at` datetime,`created_at` datetime,`updated_at` datetime,PRIMARY KEY (`id`))",
			"CREATE INDEX `idx_jobs_run_at` ON `jobs`(`run_at`)",
			"CREATE INDEX `idx_jobs_status` ON `jobs`(`status`)",
			"CREATE UNIQUE INDEX `idx_jobs_unique_key` ON `jobs`(`unique_key`)",
			"CREATE INDEX `idx_jobs_type` ON `jobs`(`type`)",
		}
		for _, statement := range schema {
			if _, err := tx.Exec(statement); err != nil {
				return err
			}
		}

		// v0.10 wrote the options in this order. The runtime reads neither,
		// but without them a new site would differ from an upgraded one.
		for _, key := range []string{"migration_global_param_line", "page_diagnostics_filled"} {
			if _, err := tx.Exec("INSERT INTO `options` (`key`,`value`) VALUES (?,?)", key, "done"); err != nil {
				return err
			}
		}

		// The 404 system page of v0.10 has no title and no content. The date
		// is text in the format that v0.10 wrote, so it does not depend on the
		// driver.
		const timeFormat = "2006-01-02 15:04:05.999999999-07:00"
		_, err := tx.Exec(
			"INSERT INTO `pages` (`name`,`slug`,`content`,`last_modified_at`,`enabled`,`contract_id`,`layout_id`,`system_key`) VALUES (?,?,?,?,?,?,?,?)",
			"", "_not-found", "", time.Now().Format(timeFormat), 1, nil, nil, "not_found",
		)
		return err
	})
}
