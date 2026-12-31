package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/umono-cms/umono/internal/service"
	"github.com/umono-cms/umono/internal/sqlite"
)

// startupTables returns the names of the tables of the database at path,
// ordered, without the tables of SQLite itself.
func startupTables(t *testing.T, path string) []string {
	t.Helper()

	db, err := sql.Open(sqlite.DriverName, path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer db.Close()

	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name")
	if err != nil {
		t.Fatalf("read the tables of %s: %v", path, err)
	}
	defer rows.Close()

	tables := []string{}

	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("read a table of %s: %v", path, err)
		}

		if len(name) >= len("sqlite_") && name[:len("sqlite_")] == "sqlite_" {
			continue
		}

		tables = append(tables, name)
	}

	if err := rows.Err(); err != nil {
		t.Fatalf("read the tables of %s: %v", path, err)
	}

	return tables
}

// TestStartupDoesNotBackUpAnEmptyDatabase: an empty database is not backed
// up. Its backup would replace the good backup of an earlier update when
// umono.db was removed or moved, and could be taken for a real one, so that
// the rollback of a later update would restore a database with no data.
func TestStartupDoesNotBackUpAnEmptyDatabase(t *testing.T) {
	tests := []struct {
		name string
		// prepare makes the project directory of the subtest ready. It
		// returns the bytes of the backup of the update, when the
		// subtest checks them.
		prepare func(t *testing.T, dir string) []byte
	}{
		{
			name:    "new site",
			prepare: func(t *testing.T, dir string) []byte { return nil },
		},
		{
			name: "empty migrations table",
			prepare: func(t *testing.T, dir string) []byte {
				t.Helper()

				db, err := sql.Open(sqlite.DriverName, filepath.Join(dir, "umono.db"))
				if err != nil {
					t.Fatalf("open umono.db: %v", err)
				}
				defer db.Close()

				if _, err := db.Exec("CREATE TABLE migrations (name TEXT NOT NULL PRIMARY KEY)"); err != nil {
					t.Fatalf("create the migrations table: %v", err)
				}

				return nil
			},
		},
		{
			name: "removed database",
			prepare: func(t *testing.T, dir string) []byte {
				t.Helper()

				// The backup of an earlier update: a database with the
				// table of a migration.
				startupDBWithTable(t, filepath.Join(dir, service.UpdateBackupName))

				data, err := os.ReadFile(filepath.Join(dir, service.UpdateBackupName))
				if err != nil {
					t.Fatalf("read %s: %v", service.UpdateBackupName, err)
				}

				return data
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newStartupProject(t)

			// No update waits for the start, and the site has no database.
			if err := os.Remove(filepath.Join(dir, service.UpdatePendingFile)); err != nil {
				t.Fatalf("remove %s: %v", service.UpdatePendingFile, err)
			}
			if err := os.Remove(filepath.Join(dir, "umono.db")); err != nil {
				t.Fatalf("remove umono.db: %v", err)
			}

			backup := tt.prepare(t, dir)

			cmd, out := startStartupHelper(t, dir, "0.11.3", "")

			waitForOutput(t, out, "helper 0.11.3 started", "listening on")

			// The process serves the site now: it is stopped.
			_ = cmd.Process.Kill()
			_ = cmd.Wait()

			// The empty database was not backed up.
			if backup == nil {
				if _, err := os.Stat(filepath.Join(dir, service.UpdateBackupName)); !os.IsNotExist(err) {
					t.Errorf("%s exists: %v\n%s", service.UpdateBackupName, err, out.String())
				}
			} else {
				// The backup of an earlier update is kept: the empty
				// database did not replace it.
				got, err := os.ReadFile(filepath.Join(dir, service.UpdateBackupName))
				if err != nil {
					t.Fatalf("read %s: %v\n%s", service.UpdateBackupName, err, out.String())
				}
				if string(got) != string(backup) {
					t.Errorf("%s holds %d bytes, want the %d bytes of the backup of the earlier update\n%s",
						service.UpdateBackupName, len(got), len(backup), out.String())
				}
			}

			// The half written backup is gone: only the rename of the
			// backup makes it the backup.
			if _, err := os.Stat(filepath.Join(dir, service.UpdateBackupTempName)); !os.IsNotExist(err) {
				t.Errorf("%s exists: %v\n%s", service.UpdateBackupTempName, err, out.String())
			}

			// The database of the site is in place: the migrations of
			// Umono ran on it.
			tables := startupTables(t, filepath.Join(dir, "umono.db"))

			found := false
			for _, name := range tables {
				if name == "options" {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("the tables of umono.db are %v, want the table options among them\n%s", tables, out.String())
			}
		})
	}
}

// TestStartupRestoresAnEmptyDatabase: a site that was installed and never
// started is updated, and the new version fails after its migrations. The
// empty database is backed up here: the previous version does not open a
// database with the migrations of the new one, so the rollback has to restore
// the empty one.
func TestStartupRestoresAnEmptyDatabase(t *testing.T) {
	dir := newStartupProject(t)

	// The database of the project is gone: the site was installed and never
	// started.
	if err := os.Remove(filepath.Join(dir, "umono.db")); err != nil {
		t.Fatalf("remove umono.db: %v", err)
	}

	cmd, out := startStartupHelper(t, dir, "0.11.3", "fail-after-migrations")

	waitForOutput(t, out, "helper 0.11.2 started", "listening on")

	// The process serves the site now: it is stopped.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	// The update is not tried again, the manifest of the previous version is
	// in place and the rollback is recorded.
	assertRolledBack(t, dir, out, service.UpdateReasonMigration, "v0.11.3/0-test: boom")

	// The backup of the update holds the empty database it took: only the
	// table of the migrations.
	tables := startupTables(t, filepath.Join(dir, service.UpdateBackupName))

	if len(tables) != 1 || tables[0] != "migrations" {
		t.Errorf("the tables of %s are %v, want only the table migrations\n%s",
			service.UpdateBackupName, tables, out.String())
	}

	// The database of the project is the one of the backup: the table of
	// the migration that failed is gone.
	if hasStartupTable(t, dir) {
		t.Errorf("the table startup_test exists\n%s", out.String())
	}
}
