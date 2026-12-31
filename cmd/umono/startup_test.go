package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/umono-cms/umono/internal/migration"
	"github.com/umono-cms/umono/internal/service"
)

// writePendingMarker writes the marker of an update that waits for a start
// in dir, with the content it holds.
func writePendingMarker(t *testing.T, dir, content string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, service.UpdatePendingFile), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", service.UpdatePendingFile, err)
	}
}

// TestTakeUpdateBackup: the backup of the update is a copy of umono.db, and
// the marker of the pending update records that the backup was taken.
func TestTakeUpdateBackup(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	// The database of the project.
	db, err := openDB("umono.db", io.Discard)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	defer sqlDB.Close()

	if _, err := sqlDB.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatalf("create the table: %v", err)
	}

	// An update waits for this start.
	writePendingMarker(t, dir, `{"version":"0.11.3"}`)

	startup, err := service.BeginUpdateStartup(dir, "0.11.3", func(string) error { return nil })
	if err != nil {
		t.Fatalf("BeginUpdateStartup: %v", err)
	}
	if !startup.Attempting() {
		t.Fatal("Attempting is false, want an update that waits for this start")
	}

	if err := takeUpdateBackup(context.Background(), startup); err != nil {
		t.Fatalf("takeUpdateBackup: %v", err)
	}

	// The backup is a copy of the database: it holds the table of the
	// database. VACUUM INTO writes a compact copy, so the bytes of the two
	// files are not the same.
	backup, err := openDB(service.UpdateBackupName, io.Discard)
	if err != nil {
		t.Fatalf("open the backup: %v", err)
	}

	backupDB, err := backup.DB()
	if err != nil {
		t.Fatalf("backup db: %v", err)
	}
	defer backupDB.Close()

	var name string
	if err := backupDB.QueryRow("SELECT name FROM sqlite_master WHERE type = 'table' AND name = 't'").Scan(&name); err != nil {
		t.Fatalf("the table of the backup: %v", err)
	}
	if name != "t" {
		t.Errorf("the backup holds the table %q, want %q", name, "t")
	}

	// The temporary file is gone: only the rename makes the backup.
	if _, err := os.Stat(service.UpdateBackupTempName); !os.IsNotExist(err) {
		t.Errorf("%s exists: %v", service.UpdateBackupTempName, err)
	}

	// The marker records the backup.
	marker, err := os.ReadFile(filepath.Join(dir, service.UpdatePendingFile))
	if err != nil {
		t.Fatalf("read %s: %v", service.UpdatePendingFile, err)
	}
	if got, want := string(marker), `{"attempted":true,"backup_taken":true,"version":"0.11.3"}`; got != want {
		t.Errorf("%s holds %s, want %s", service.UpdatePendingFile, got, want)
	}
}

// TestTakeUpdateBackupReplacesTheEarlierBackup: the backup of an earlier
// update is replaced by the backup of this update.
func TestTakeUpdateBackupReplacesTheEarlierBackup(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	db, err := openDB("umono.db", io.Discard)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	defer sqlDB.Close()

	// A database without a table is empty and is not backed up.
	if _, err := sqlDB.Exec("CREATE TABLE t (id INTEGER)"); err != nil {
		t.Fatalf("create table: %v", err)
	}

	if err := os.WriteFile(service.UpdateBackupName, []byte("the old backup"), 0o644); err != nil {
		t.Fatalf("write %s: %v", service.UpdateBackupName, err)
	}

	startup, err := service.BeginUpdateStartup(dir, "0.11.3", func(string) error { return nil })
	if err != nil {
		t.Fatalf("BeginUpdateStartup: %v", err)
	}

	if err := takeUpdateBackup(context.Background(), startup); err != nil {
		t.Fatalf("takeUpdateBackup: %v", err)
	}

	backup, err := os.ReadFile(service.UpdateBackupName)
	if err != nil {
		t.Fatalf("read %s: %v", service.UpdateBackupName, err)
	}
	if string(backup) == "the old backup" {
		t.Errorf("%s still holds the backup of the earlier update", service.UpdateBackupName)
	}
}

// TestTakeUpdateBackupOfAnEmptyDatabase: an empty database is not backed up,
// so the backup of an earlier update is kept. While an update waits, it is
// backed up anyway, and its backup replaces the earlier one.
func TestTakeUpdateBackupOfAnEmptyDatabase(t *testing.T) {
	databases := []struct {
		name    string
		changes []string
	}{
		{
			name: "no table",
		},
		{
			name:    "the migrations table without a row",
			changes: []string{"CREATE TABLE migrations (name TEXT NOT NULL PRIMARY KEY)"},
		},
	}

	scenarios := []struct {
		name          string
		pending       string
		earlierBackup bool
		taken         bool
	}{
		{
			name: "no update waits",
		},
		{
			name:          "no update waits with an earlier backup",
			earlierBackup: true,
		},
		{
			name:          "an update waits",
			pending:       `{"version":"0.11.3"}`,
			earlierBackup: true,
			taken:         true,
		},
	}

	for _, database := range databases {
		for _, scenario := range scenarios {
			t.Run(database.name+"/"+scenario.name, func(t *testing.T) {
				dir := t.TempDir()
				t.Chdir(dir)

				// The database of the project.
				db, err := openDB("umono.db", io.Discard)
				if err != nil {
					t.Fatalf("open db: %v", err)
				}

				sqlDB, err := db.DB()
				if err != nil {
					t.Fatalf("db: %v", err)
				}
				t.Cleanup(func() {
					sqlDB.Close()
				})

				for _, change := range database.changes {
					if _, err := sqlDB.Exec(change); err != nil {
						t.Fatalf("%s: %v", change, err)
					}
				}

				// The backup of an earlier update.
				if scenario.earlierBackup {
					if err := os.WriteFile(service.UpdateBackupName, []byte("the old backup"), 0o644); err != nil {
						t.Fatalf("write %s: %v", service.UpdateBackupName, err)
					}
				}

				// An update waits for this start.
				if scenario.pending != "" {
					writePendingMarker(t, dir, scenario.pending)
				}

				startup, err := service.BeginUpdateStartup(dir, "0.11.3", func(string) error { return nil })
				if err != nil {
					t.Fatalf("BeginUpdateStartup: %v", err)
				}
				if attempting := startup.Attempting(); attempting != (scenario.pending != "") {
					t.Fatalf("Attempting is %t, want %t", attempting, scenario.pending != "")
				}

				if err := takeUpdateBackup(context.Background(), startup); err != nil {
					t.Fatalf("takeUpdateBackup: %v", err)
				}

				switch {
				case scenario.taken:
					backup, err := os.ReadFile(service.UpdateBackupName)
					if err != nil {
						t.Fatalf("read %s: %v", service.UpdateBackupName, err)
					}
					if string(backup) == "the old backup" {
						t.Errorf("%s still holds the backup of the earlier update", service.UpdateBackupName)
					}

					// The marker records the backup.
					marker, err := os.ReadFile(filepath.Join(dir, service.UpdatePendingFile))
					if err != nil {
						t.Fatalf("read %s: %v", service.UpdatePendingFile, err)
					}
					if want := `"backup_taken":true`; !strings.Contains(string(marker), want) {
						t.Errorf("%s holds %s, want it to hold %s", service.UpdatePendingFile, marker, want)
					}
				case scenario.earlierBackup:
					backup, err := os.ReadFile(service.UpdateBackupName)
					if err != nil {
						t.Fatalf("read %s: %v", service.UpdateBackupName, err)
					}
					if string(backup) != "the old backup" {
						t.Errorf("%s holds %q, want %q", service.UpdateBackupName, backup, "the old backup")
					}
				default:
					if _, err := os.Stat(service.UpdateBackupName); !os.IsNotExist(err) {
						t.Errorf("%s exists: %v", service.UpdateBackupName, err)
					}
				}
			})
		}
	}
}

// TestTakeUpdateBackupWithoutAnUpdate: a database that is not empty is
// backed up even when no update waits for this start, so that the backup of
// a site of v0.10 or of v0.11 holds the tables of the site.
func TestTakeUpdateBackupWithoutAnUpdate(t *testing.T) {
	databases := []struct {
		name    string
		changes []string
	}{
		{
			name:    "a site of v0.10",
			changes: []string{"CREATE TABLE pages (id INTEGER PRIMARY KEY, name TEXT, slug TEXT, content TEXT)"},
		},
		{
			name: "a site of v0.11",
			changes: []string{
				"CREATE TABLE pages (id INTEGER PRIMARY KEY, name TEXT, slug TEXT, content TEXT)",
				"CREATE TABLE migrations (name TEXT NOT NULL PRIMARY KEY)",
				"INSERT INTO migrations (name) VALUES ('v0.11.0/0-baseline')",
			},
		},
	}

	for _, database := range databases {
		t.Run(database.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)

			// The database of the project.
			db, err := openDB("umono.db", io.Discard)
			if err != nil {
				t.Fatalf("open db: %v", err)
			}

			sqlDB, err := db.DB()
			if err != nil {
				t.Fatalf("db: %v", err)
			}
			t.Cleanup(func() {
				sqlDB.Close()
			})

			for _, change := range database.changes {
				if _, err := sqlDB.Exec(change); err != nil {
					t.Fatalf("%s: %v", change, err)
				}
			}

			// No update waits for this start.
			startup, err := service.BeginUpdateStartup(dir, "0.11.3", func(string) error { return nil })
			if err != nil {
				t.Fatalf("BeginUpdateStartup: %v", err)
			}
			if startup.Attempting() {
				t.Fatal("Attempting is true, want no update that waits for this start")
			}

			if err := takeUpdateBackup(context.Background(), startup); err != nil {
				t.Fatalf("takeUpdateBackup: %v", err)
			}

			// The backup is a copy of the database: it holds the table of the
			// pages of the site.
			backup, err := openDB(service.UpdateBackupName, io.Discard)
			if err != nil {
				t.Fatalf("open the backup: %v", err)
			}

			backupDB, err := backup.DB()
			if err != nil {
				t.Fatalf("backup db: %v", err)
			}
			defer backupDB.Close()

			var name string
			if err := backupDB.QueryRow("SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'pages'").Scan(&name); err != nil {
				t.Fatalf("the table of the pages of the backup: %v", err)
			}
			if name != "pages" {
				t.Errorf("the backup holds the table %q, want %q", name, "pages")
			}
		})
	}
}

// TestRollbackReason checks the reason and the detail of the rollback of an
// update whose start failed with each kind of error.
func TestRollbackReason(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		reason string
		detail string
	}{
		{
			name:   "a failed migration",
			err:    fmt.Errorf("migrate err: %w", &migration.FailedError{Name: "v0.11.3/0-a", Err: errors.New("boom")}),
			reason: service.UpdateReasonMigration,
			detail: "v0.11.3/0-a: boom",
		},
		{
			name: "failing active themes",
			err: fmt.Errorf("migrate err: %w", &activeThemesError{failures: []service.ActiveThemeFailure{
				{Path: "themes/base", Err: errors.New("missing built.toml")},
				{Path: "themes/brand", Err: errors.New("contract changed")},
			}}),
			reason: service.UpdateReasonTheme,
			detail: "themes/base: missing built.toml\nthemes/brand: contract changed",
		},
		{
			name:   "another error of startup",
			err:    errors.New("listen tcp :8999: bind: address already in use"),
			reason: service.UpdateReasonStartup,
			detail: "listen tcp :8999: bind: address already in use",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reason, detail := rollbackReason(tt.err)
			if reason != tt.reason {
				t.Errorf("reason = %q, want %q", reason, tt.reason)
			}
			if detail != tt.detail {
				t.Errorf("detail = %q, want %q", detail, tt.detail)
			}
		})
	}
}
