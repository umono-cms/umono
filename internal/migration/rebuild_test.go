package migration

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// rebuildName is the name of the migration that rebuilds the tables.
const rebuildName = "v0.11.0/1-rebuild-tables"

// rebuildOf returns the registered migration that rebuilds the tables.
func rebuildOf(t *testing.T) migration {
	t.Helper()

	for _, m := range registered {
		if m.name == rebuildName {
			return m
		}
	}

	t.Fatalf("migration %s is not registered", rebuildName)
	return migration{}
}

// dataOf returns the rows of every table of v0.10 and of sqlite_sequence, one
// line per row: the name of the table, then the rowid and the quoted value
// and the type of every column.
func dataOf(t *testing.T, db *sql.DB) []string {
	t.Helper()

	tables := make([]string, 0, len(v010Tables)+1)
	for _, table := range v010Tables {
		tables = append(tables, table.name)
	}
	tables = append(tables, "sqlite_sequence")

	var data []string
	for _, table := range tables {
		columns := rowsOf(t, db, fmt.Sprintf("SELECT name FROM pragma_table_info('%s')", table))

		parts := []string{"rowid"}
		for _, column := range columns {
			parts = append(parts, fmt.Sprintf("quote(`%s`), typeof(`%s`)", column, column))
		}

		query := fmt.Sprintf("SELECT %s FROM `%s` ORDER BY rowid", strings.Join(parts, ", "), table)
		for _, row := range rowsOf(t, db, query) {
			data = append(data, table+": "+row)
		}
	}

	return data
}

// masterOf returns the schema of the database, without the migrations table
// and without sqlite_sequence, as SQLite reports it. The index of the
// migrations table is left out too.
func masterOf(t *testing.T, db *sql.DB) []string {
	t.Helper()

	return rowsOf(t, db, "SELECT type, name, tbl_name, sql FROM sqlite_master WHERE tbl_name NOT IN ('migrations', 'sqlite_sequence') ORDER BY rowid")
}

// TestRebuildTablesGivesTheSchemaOfASetupFromNothing checks that the
// migration that rebuilds the tables gives a site that an older version set
// up the schema of a site that v0.10 set up from nothing, without changing
// its rows. The site of the test is older than the baseline: its table pages
// was rebuilt by the AutoMigrate of GORM, its indexes of jobs are in another
// order, and its sequences and rowids have gaps.
func TestRebuildTablesGivesTheSchemaOfASetupFromNothing(t *testing.T) {
	want := masterOf(t, newV010DB(t))

	db := newV010DB(t)

	// The AutoMigrate of GORM rebuilt the table pages of a site that was set
	// up before v0.9.0, and wrote the statement of the new table with the
	// name of the table between double quotes.
	changes := []string{
		"CREATE TABLE `pages__temp` (`id` integer PRIMARY KEY AUTOINCREMENT,`name` text,`slug` text,`content` text,`last_modified_at` datetime,`enabled` numeric,`contract_id` integer,`layout_id` text,`system_key` text,CONSTRAINT `fk_pages_contract` FOREIGN KEY (`contract_id`) REFERENCES `contracts`(`id`) ON DELETE RESTRICT ON UPDATE CASCADE)",
		"INSERT INTO `pages__temp` SELECT * FROM `pages`",
		"DROP TABLE `pages`",
		"ALTER TABLE `pages__temp` RENAME TO `pages`",
		"CREATE UNIQUE INDEX `idx_pages_system_key` ON `pages`(`system_key`)",
		"CREATE INDEX `idx_pages_contract_id` ON `pages`(`contract_id`)",
		"CREATE UNIQUE INDEX `idx_pages_slug` ON `pages`(`slug`)",
		"DROP INDEX `idx_jobs_run_at`",
		"CREATE INDEX `idx_jobs_run_at` ON `jobs`(`run_at`)",
		"INSERT INTO `components` (`id`,`name`,`content`) VALUES (1,'SITE_HEADER','# Header')",
		"INSERT INTO `components` (`id`,`name`,`content`) VALUES (2,'GONE','x')",
		"DELETE FROM `components` WHERE id = 2",
		"INSERT INTO `pages` (`name`,`slug`,`content`,`enabled`) VALUES ('Home','home','# Home',1)",
		"INSERT INTO `storages` (`id`,`name`,`type`,`config`) VALUES ('s3-a','A','s3',CAST('{}' AS BLOB))",
		"INSERT INTO `storages` (`id`,`name`,`type`,`config`) VALUES ('s3-b','B','s3',CAST('{}' AS BLOB))",
		"DELETE FROM `storages` WHERE id = 's3-a'",
		"INSERT INTO `jobs` (`id`,`type`,`payload`,`status`,`run_at`) VALUES ('job-1','media.variant.generate',CAST('{}' AS BLOB),'failed','2026-11-25 10:11:00+00:00')",
	}
	for _, change := range changes {
		if _, err := db.Exec(change); err != nil {
			t.Fatalf("%s: %v", change, err)
		}
	}

	if got := masterOf(t, db); slices.Equal(got, want) {
		t.Fatal("the old site was not set up: its schema is the schema of a setup from nothing")
	}

	before := dataOf(t, db)

	// The runner creates the record before it applies a migration.
	if _, err := db.Exec(createTable); err != nil {
		t.Fatalf("create the migrations table: %v", err)
	}

	if err := apply(context.Background(), db, rebuildOf(t), false); err != nil {
		t.Fatalf("apply the rebuild of the tables: %v", err)
	}

	if got := masterOf(t, db); !slices.Equal(got, want) {
		t.Errorf("the schema of the site after the rebuild:\n got %q\nwant %q", got, want)
	}
	if got := dataOf(t, db); !slices.Equal(got, before) {
		t.Errorf("the rows of the site after the rebuild:\n got %q\nwant %q", got, before)
	}
}
