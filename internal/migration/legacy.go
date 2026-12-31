package migration

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// baselineName is the name of the migration that sets up the state of a
// database that v0.10 set up from nothing.
const baselineName = "v0.11.0/0-baseline"

// beforeV010URL is the page of the docs that tells how a site of a version
// before v0.10 moves to the last patch of v0.10.
const beforeV010URL = "https://docs.umono.dev/upgrading/before-v0-10/"

// v010Tables are the tables of v0.10 and their columns. Every database that
// v0.10 opened has them, whatever version set it up, because the schema of
// the versions before it only grew. The order of the columns and the way GORM
// wrote their types can differ from site to site, so only the names are
// compared.
var v010Tables = []struct {
	name    string
	columns []string
}{
	{"components", []string{"id", "name", "content", "last_modified_at"}},
	{"site_contexts", []string{"id", "key", "source", "created_at", "updated_at"}},
	{"contracts", []string{"id", "org", "name", "major", "minor", "source", "checksum", "created_at"}},
	{"pages", []string{"id", "name", "slug", "content", "last_modified_at", "enabled", "contract_id", "layout_id", "system_key"}},
	{"page_diagnostics", []string{"id", "page_id", "code", "message", "source"}},
	{"options", []string{"id", "key", "value"}},
	{"favicons", []string{"id", "content", "content_type", "sha256", "updated_at"}},
	{"storages", []string{"id", "name", "type", "config", "created_at", "updated_at"}},
	{"media", []string{"id", "storage_id", "original_name", "path_key", "mime_type", "size", "metadata", "hash", "created_at", "updated_at"}},
	{"media_variants", []string{"id", "media_id", "path_key", "size", "mime_type", "metadata", "created_at", "updated_at"}},
	{"secrets", []string{"id", "ciphertext"}},
	{"jobs", []string{"id", "type", "unique_key", "payload", "status", "attempts", "max_retry", "run_at", "last_error", "last_error_at", "finished_at", "created_at", "updated_at"}},
}

// adopt handles a database that has no record of the applied migrations,
// before the runner reads the record. An empty database is left as it is, and
// the runner applies every migration to it, the baseline first. A database
// with the tables and the columns of v0.10 gets the baseline in its record,
// without running it: its tables are there already and its data stays where
// it is. Any other database is from a version before v0.10, and adopt refuses
// it without changing it. A database with a record is left as it is. before is
// called right before the baseline is recorded, and is never called for a
// database that adopt does not change.
func adopt(ctx context.Context, db *sql.DB, before func() error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	tables, err := tablesOf(ctx, tx)
	if err != nil {
		return err
	}

	has, err := hasRecord(ctx, tx, tables)
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	delete(tables, "migrations")

	if len(tables) == 0 {
		return nil
	}

	missing, err := missingOfV010(ctx, tx, tables)
	if err != nil {
		return err
	}
	if missing != "" {
		return &RefusedError{Reason: ReasonOlderThanV010, Message: fmt.Sprintf("the database is from a version of Umono before v0.10 (%s): upgrade the site to the last patch of v0.10 first, see %s", missing, beforeV010URL)}
	}

	if err := before(); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, createTable); err != nil {
		return fmt.Errorf("create the migrations table: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO migrations (name) VALUES (?)", baselineName); err != nil {
		return fmt.Errorf("record migration %s: %w", baselineName, err)
	}

	return tx.Commit()
}

// hasRecord reports whether the migrations table exists and has a row, that
// is, whether the database has a record of the applied migrations. tables are
// the tables of the database.
func hasRecord(ctx context.Context, tx *sql.Tx, tables map[string]bool) (bool, error) {
	if !tables["migrations"] {
		return false, nil
	}

	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM migrations").Scan(&count); err != nil {
		return false, fmt.Errorf("read the migrations table: %w", err)
	}

	return count > 0, nil
}

// Empty reports whether the database is empty: it has no table, or only the
// migrations table without a row. The tables of SQLite itself do not count. A
// database with a record of the applied migrations is not empty, because it
// is a real site. It only reads the database and writes nothing.
func Empty(ctx context.Context, db *sql.DB) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	tables, err := tablesOf(ctx, tx)
	if err != nil {
		return false, err
	}

	has, err := hasRecord(ctx, tx, tables)
	if err != nil {
		return false, err
	}
	if has {
		return false, nil
	}
	delete(tables, "migrations")

	return len(tables) == 0, nil
}

// tablesOf returns the names of the tables of the database, without the
// tables of SQLite itself.
func tablesOf(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return nil, fmt.Errorf("read the tables: %w", err)
	}
	defer rows.Close()

	tables := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("read the tables: %w", err)
		}
		if strings.HasPrefix(name, "sqlite_") {
			continue
		}
		tables[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the tables: %w", err)
	}

	return tables, nil
}

// missingOfV010 returns the first table or column of v0.10 that the database
// lacks, as in "no table favicons" or "no column pages.system_key", and ""
// when it has all of them. tables are the tables of the database.
func missingOfV010(ctx context.Context, tx *sql.Tx, tables map[string]bool) (string, error) {
	for _, table := range v010Tables {
		if !tables[table.name] {
			return "no table " + table.name, nil
		}

		columns, err := columnsOf(ctx, tx, table.name)
		if err != nil {
			return "", err
		}
		for _, column := range table.columns {
			if !columns[column] {
				return "no column " + table.name + "." + column, nil
			}
		}
	}

	return "", nil
}

// columnsOf returns the names of the columns of the table.
func columnsOf(ctx context.Context, tx *sql.Tx, table string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, "SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return nil, fmt.Errorf("read the columns of %s: %w", table, err)
	}
	defer rows.Close()

	columns := make(map[string]bool)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("read the columns of %s: %w", table, err)
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the columns of %s: %w", table, err)
	}

	return columns, nil
}
