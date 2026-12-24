package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/migration"
	"github.com/umono-cms/umono/internal/sqlite"
)

// newV010DB sets up umono.db in the state that v0.10 set up: the schema of
// v0.10 and its data, and no record of the applied migrations.
func newV010DB(t *testing.T) {
	t.Helper()

	db, err := openDB("umono.db", io.Discard)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db: %v", err)
	}

	if err := migration.Run(context.Background(), sqlDB); err != nil {
		t.Fatalf("run the migrations: %v", err)
	}

	// The record of the applied migrations is dropped, so the database
	// looks like one that v0.10 set up.
	if _, err := sqlDB.Exec("DROP TABLE migrations"); err != nil {
		t.Fatalf("drop the migrations table: %v", err)
	}

	// The tables that the migrations after the baseline set up are dropped
	// too: v0.10 did not have them.
	if _, err := sqlDB.Exec("DROP TABLE applied_updates"); err != nil {
		t.Fatalf("drop the applied_updates table: %v", err)
	}

	if _, err := sqlDB.Exec("DROP TABLE admin_api_tokens"); err != nil {
		t.Fatalf("drop the admin_api_tokens table: %v", err)
	}

	if _, err := sqlDB.Exec(
		"INSERT INTO pages (name, slug, content, enabled) VALUES (?, ?, ?, ?)",
		"Post", "post", "hello", 1,
	); err != nil {
		t.Fatalf("insert the page: %v", err)
	}

	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
}

// sumOf returns the SHA-256 of the file at path, in hex.
func sumOf(t *testing.T, path string) string {
	t.Helper()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	sum := sha256.Sum256(content)

	return hex.EncodeToString(sum[:])
}

// decodeReport decodes the report that the check mode wrote to stdout.
func decodeReport(t *testing.T, stdout *bytes.Buffer) checkReport {
	t.Helper()

	var report checkReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("decode the report %q: %v", stdout.String(), err)
	}

	return report
}

// assertNoCopy checks that the copy of the database and its side files are
// gone.
func assertNoCopy(t *testing.T) {
	t.Helper()

	for _, path := range []string{
		"umono.db.check",
		"umono.db.check-journal",
		"umono.db.check-wal",
		"umono.db.check-shm",
	} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s exists, want it to be gone", path)
		}
	}
}

// The check of a database that v0.10 set up passes, and the live database is
// not changed.
func TestCheckPassesOnADatabaseOfV010(t *testing.T) {
	t.Chdir(t.TempDir())
	newV010DB(t)

	before := sumOf(t, "umono.db")

	var stdout, stderr bytes.Buffer
	if code := runCheck(context.Background(), &stdout, &stderr); code != 0 {
		t.Fatalf("run check: exit code = %d, want 0; stderr: %s", code, stderr.String())
	}

	report := decodeReport(t, &stdout)
	if report.Version != umono.Version {
		t.Errorf("report version = %q, want %q", report.Version, umono.Version)
	}
	if !report.Passed {
		t.Errorf("report passed = false, want true; failures: %v", report.Failures)
	}
	if len(report.Failures) != 0 {
		t.Errorf("report failures = %v, want none", report.Failures)
	}

	if after := sumOf(t, "umono.db"); after != before {
		t.Errorf("the sum of umono.db = %s, want %s", after, before)
	}

	db, err := openDB("umono.db", io.Discard)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	dbSQL, err := db.DB()
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() {
		dbSQL.Close()
	})

	var tables []string
	if err := db.Raw("SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?", "migrations").Scan(&tables).Error; err != nil {
		t.Fatalf("read the tables: %v", err)
	}
	if len(tables) != 0 {
		t.Errorf("the database has the migrations table, want none")
	}

	assertNoCopy(t)
}

// The check of an empty database passes.
func TestCheckPassesOnAnEmptyDatabase(t *testing.T) {
	t.Chdir(t.TempDir())

	if err := os.WriteFile("umono.db", nil, 0o666); err != nil {
		t.Fatalf("write umono.db: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := runCheck(context.Background(), &stdout, &stderr); code != 0 {
		t.Fatalf("run check: exit code = %d, want 0; stderr: %s", code, stderr.String())
	}

	report := decodeReport(t, &stdout)
	if !report.Passed {
		t.Errorf("report passed = false, want true; failures: %v", report.Failures)
	}

	assertNoCopy(t)
}

// The check of a database that is from a version before v0.10 fails, and the
// live database is not changed.
func TestCheckReportsADatabaseBeforeV010(t *testing.T) {
	t.Chdir(t.TempDir())

	db, err := openDB("umono.db", io.Discard)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.Exec("CREATE TABLE pages (id integer primary key, name text)").Error; err != nil {
		t.Fatalf("create the pages table: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	before := sumOf(t, "umono.db")

	var stdout, stderr bytes.Buffer
	if code := runCheck(context.Background(), &stdout, &stderr); code != 1 {
		t.Fatalf("run check: exit code = %d, want 1; stderr: %s", code, stderr.String())
	}

	report := decodeReport(t, &stdout)
	if report.Passed {
		t.Error("report passed = true, want false")
	}
	if len(report.Failures) != 1 {
		t.Fatalf("report failures = %v, want one", report.Failures)
	}
	failure := report.Failures[0]
	if failure.Kind != "database" {
		t.Errorf("failure kind = %q, want %q", failure.Kind, "database")
	}
	if failure.Reason != migration.ReasonOlderThanV010 {
		t.Errorf("failure reason = %q, want %q", failure.Reason, migration.ReasonOlderThanV010)
	}
	if failure.Error == "" {
		t.Error("failure error is empty, want a message")
	}

	if after := sumOf(t, "umono.db"); after != before {
		t.Errorf("the sum of umono.db = %s, want %s", after, before)
	}

	assertNoCopy(t)
}

// The check of a database whose record has a migration that the binary does
// not know fails, and the live database is not changed.
func TestCheckReportsAnUnknownName(t *testing.T) {
	t.Chdir(t.TempDir())
	newV010DB(t)

	db, err := openDB("umono.db", io.Discard)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.Exec("CREATE TABLE migrations (name TEXT NOT NULL PRIMARY KEY)").Error; err != nil {
		t.Fatalf("create the migrations table: %v", err)
	}
	for _, name := range []string{"v0.11.0/0-baseline", "v9.0.0/0-new"} {
		if err := db.Exec("INSERT INTO migrations (name) VALUES (?)", name).Error; err != nil {
			t.Fatalf("insert %s: %v", name, err)
		}
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	before := sumOf(t, "umono.db")

	var stdout, stderr bytes.Buffer
	if code := runCheck(context.Background(), &stdout, &stderr); code != 1 {
		t.Fatalf("run check: exit code = %d, want 1; stderr: %s", code, stderr.String())
	}

	report := decodeReport(t, &stdout)
	if report.Passed {
		t.Error("report passed = true, want false")
	}
	if len(report.Failures) != 1 {
		t.Fatalf("report failures = %v, want one", report.Failures)
	}
	failure := report.Failures[0]
	if failure.Kind != "database" {
		t.Errorf("failure kind = %q, want %q", failure.Kind, "database")
	}
	if failure.Reason != migration.ReasonUnknownName {
		t.Errorf("failure reason = %q, want %q", failure.Reason, migration.ReasonUnknownName)
	}
	if !strings.Contains(failure.Error, "v9.0.0/0-new") {
		t.Errorf("failure error = %q, want it to contain the name of the unknown migration", failure.Error)
	}

	if after := sumOf(t, "umono.db"); after != before {
		t.Errorf("the sum of umono.db = %s, want %s", after, before)
	}

	assertNoCopy(t)
}

// The check of a database whose record skips a migration fails.
func TestCheckReportsASkippedName(t *testing.T) {
	t.Chdir(t.TempDir())
	newV010DB(t)

	original := migrate
	t.Cleanup(func() {
		migrate = original
	})
	migrate = func(ctx context.Context, db *sql.DB) error {
		return &migration.RefusedError{
			Reason:  migration.ReasonSkippedName,
			Message: "v0.11.1/0-c is not applied, but v0.12.0/0-b, which comes after it, is",
		}
	}

	var stdout, stderr bytes.Buffer
	if code := runCheck(context.Background(), &stdout, &stderr); code != 1 {
		t.Fatalf("run check: exit code = %d, want 1; stderr: %s", code, stderr.String())
	}

	report := decodeReport(t, &stdout)
	if report.Passed {
		t.Error("report passed = true, want false")
	}
	if len(report.Failures) != 1 {
		t.Fatalf("report failures = %v, want one", report.Failures)
	}
	failure := report.Failures[0]
	if failure.Kind != "database" {
		t.Errorf("failure kind = %q, want %q", failure.Kind, "database")
	}
	if failure.Reason != migration.ReasonSkippedName {
		t.Errorf("failure reason = %q, want %q", failure.Reason, migration.ReasonSkippedName)
	}
	want := "v0.11.1/0-c is not applied, but v0.12.0/0-b, which comes after it, is"
	if failure.Error != want {
		t.Errorf("failure error = %q, want %q", failure.Error, want)
	}

	assertNoCopy(t)
}

// The check of a database whose migration fails reports the migration, and
// the live database is not changed.
func TestCheckReportsAFailedMigration(t *testing.T) {
	t.Chdir(t.TempDir())
	newV010DB(t)

	original := migrate
	t.Cleanup(func() {
		migrate = original
	})
	migrate = func(ctx context.Context, db *sql.DB) error {
		if err := migration.Run(ctx, db); err != nil {
			return err
		}

		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "CREATE TABLE check_test (id integer primary key)"); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}

		return &migration.FailedError{Name: "v0.11.0/9-test", Err: errors.New("boom")}
	}

	before := sumOf(t, "umono.db")

	var stdout, stderr bytes.Buffer
	if code := runCheck(context.Background(), &stdout, &stderr); code != 1 {
		t.Fatalf("run check: exit code = %d, want 1; stderr: %s", code, stderr.String())
	}

	report := decodeReport(t, &stdout)
	if report.Passed {
		t.Error("report passed = true, want false")
	}
	if len(report.Failures) != 1 {
		t.Fatalf("report failures = %v, want one", report.Failures)
	}
	failure := report.Failures[0]
	if failure.Kind != "migration" {
		t.Errorf("failure kind = %q, want %q", failure.Kind, "migration")
	}
	if failure.Migration != "v0.11.0/9-test" {
		t.Errorf("failure migration = %q, want %q", failure.Migration, "v0.11.0/9-test")
	}
	if failure.Error != "boom" {
		t.Errorf("failure error = %q, want %q", failure.Error, "boom")
	}

	if after := sumOf(t, "umono.db"); after != before {
		t.Errorf("the sum of umono.db = %s, want %s", after, before)
	}

	db, err := openDB("umono.db", io.Discard)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	dbSQL, err := db.DB()
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() {
		dbSQL.Close()
	})

	var tables []string
	if err := db.Raw("SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?", "check_test").Scan(&tables).Error; err != nil {
		t.Fatalf("read the tables: %v", err)
	}
	if len(tables) != 0 {
		t.Error("the database has the check_test table, want none")
	}

	assertNoCopy(t)
}

// The check of a project without a database fails and writes to stderr.
func TestCheckFailsWithoutADatabase(t *testing.T) {
	t.Chdir(t.TempDir())

	var stdout, stderr bytes.Buffer
	if code := runCheck(context.Background(), &stdout, &stderr); code != 1 {
		t.Fatalf("run check: exit code = %d, want 1", code)
	}

	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want it to be empty", stdout.String())
	}
	if stderr.Len() == 0 {
		t.Error("stderr is empty, want a message")
	}

	if _, err := os.Stat("umono.db"); !errors.Is(err, os.ErrNotExist) {
		t.Error("umono.db exists, want it to be absent")
	}

	assertNoCopy(t)
}

// visitorThemeDir returns the absolute path of the theme package in
// testdata/visitor/theme. The path is absolute, because the tests that use it
// change the working directory.
func visitorThemeDir(t *testing.T) string {
	t.Helper()

	dir, err := filepath.Abs(filepath.Join("testdata", "visitor", "theme"))
	if err != nil {
		t.Fatalf("abs %s: %v", filepath.Join("testdata", "visitor", "theme"), err)
	}

	return dir
}

// newV010DBWithTheme sets up umono.db in the state that v0.10 set up and
// installs the theme package of testdata/visitor/theme as its active theme.
// The database gets the schema of the current version, so the check of the
// themes can read it.
func newV010DBWithTheme(t *testing.T) {
	t.Helper()

	dir := visitorThemeDir(t)

	t.Chdir(t.TempDir())
	newV010DB(t)

	db, err := openDB("umono.db", io.Discard)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	if err := migration.Run(context.Background(), sqlDB); err != nil {
		t.Fatalf("run the migrations: %v", err)
	}
	installVisitorTheme(t, db, dir)
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}
}

// The check of a project with an active theme passes.
func TestCheckPassesWithAnActiveTheme(t *testing.T) {
	newV010DBWithTheme(t)

	var stdout, stderr bytes.Buffer
	if code := runCheck(context.Background(), &stdout, &stderr); code != 0 {
		t.Fatalf("run check: exit code = %d, want 0; stderr: %s", code, stderr.String())
	}

	report := decodeReport(t, &stdout)
	if !report.Passed {
		t.Errorf("report passed = false, want true; failures: %v", report.Failures)
	}
	if len(report.Failures) != 0 {
		t.Errorf("report failures = %v, want none", report.Failures)
	}

	assertNoCopy(t)
}

// The check of a project whose active theme is broken reports the theme and
// fails.
func TestCheckReportsABrokenActiveTheme(t *testing.T) {
	newV010DBWithTheme(t)

	// A file of the theme changes after its installation, so the checks of
	// the theme fail.
	license := filepath.Join("themes", "acme", "minimal", "0.1.0", "LICENSE")
	f, err := os.OpenFile(license, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatalf("open %s: %v", license, err)
	}
	if _, err := f.WriteString("changed\n"); err != nil {
		f.Close()
		t.Fatalf("write %s: %v", license, err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close %s: %v", license, err)
	}

	var stdout, stderr bytes.Buffer
	if code := runCheck(context.Background(), &stdout, &stderr); code != 1 {
		t.Fatalf("run check: exit code = %d, want 1; stderr: %s", code, stderr.String())
	}

	report := decodeReport(t, &stdout)
	if report.Passed {
		t.Error("report passed = true, want false")
	}
	if len(report.Failures) != 1 {
		t.Fatalf("report failures = %v, want one", report.Failures)
	}
	failure := report.Failures[0]
	if failure.Kind != "theme" {
		t.Errorf("failure kind = %q, want %q", failure.Kind, "theme")
	}
	if failure.Theme != "acme/minimal/0.1.0" {
		t.Errorf("failure theme = %q, want %q", failure.Theme, "acme/minimal/0.1.0")
	}
	if failure.Rule == "" {
		t.Error("failure rule is empty, want the rule that failed")
	}

	assertNoCopy(t)
}

// The check removes a copy of the database that a check that was stopped left
// behind.
func TestCheckRemovesALeftoverCopy(t *testing.T) {
	t.Chdir(t.TempDir())
	newV010DB(t)

	if err := os.WriteFile("umono.db.check", []byte("leftover"), 0o666); err != nil {
		t.Fatalf("write umono.db.check: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := runCheck(context.Background(), &stdout, &stderr); code != 0 {
		t.Fatalf("run check: exit code = %d, want 0; stderr: %s", code, stderr.String())
	}

	report := decodeReport(t, &stdout)
	if !report.Passed {
		t.Errorf("report passed = false, want true; failures: %v", report.Failures)
	}
	if len(report.Failures) != 0 {
		t.Errorf("report failures = %v, want none", report.Failures)
	}

	assertNoCopy(t)
}

// The check ignores the hot journal of a copy of the database that a check
// that was stopped in the middle of a migration left behind.
//
// SQLite also discards the journal of a database file that does not exist
// when VACUUM INTO writes the new copy, so this test shows that the check
// passes, and TestRemoveDBRemovesTheSideFiles shows that the check removes
// the journal itself.
func TestCheckIgnoresTheHotJournalOfALeftoverCopy(t *testing.T) {
	t.Chdir(t.TempDir())
	newV010DB(t)

	// A database with a hot journal: the journal of a transaction that was
	// rolled back is played back when the database is opened again.
	db, err := sql.Open(sqlite.DriverName, "leftover.db?_pragma=journal_mode(DELETE)&_pragma=synchronous(OFF)")
	if err != nil {
		t.Fatalf("open leftover.db: %v", err)
	}
	db.SetMaxOpenConns(1)

	if _, err := db.Exec("CREATE TABLE leftover (id INTEGER PRIMARY KEY, v TEXT)"); err != nil {
		t.Fatalf("create the leftover table: %v", err)
	}

	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("begin the transaction: %v", err)
	}
	if _, err := tx.Exec("CREATE TABLE other (id INTEGER)"); err != nil {
		tx.Rollback()
		t.Fatalf("create the other table: %v", err)
	}
	for range 200 {
		if _, err := tx.Exec("INSERT INTO leftover (v) VALUES (?)", strings.Repeat("x", 500)); err != nil {
			tx.Rollback()
			t.Fatalf("insert a row: %v", err)
		}
	}

	// The copy of the database and its journal are the leftovers of a check
	// that was stopped in the middle of a migration.
	copyFile(t, "leftover.db", "umono.db.check")
	copyFile(t, "leftover.db-journal", "umono.db.check-journal")

	if err := tx.Rollback(); err != nil {
		t.Fatalf("roll back the transaction: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close leftover.db: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := runCheck(context.Background(), &stdout, &stderr); code != 0 {
		t.Fatalf("run check: exit code = %d, want 0; stderr: %s", code, stderr.String())
	}

	report := decodeReport(t, &stdout)
	if !report.Passed {
		t.Errorf("report passed = false, want true; failures: %v", report.Failures)
	}
	if len(report.Failures) != 0 {
		t.Errorf("report failures = %v, want none", report.Failures)
	}

	assertNoCopy(t)
}

// copyFile copies the file at src to dst. The file must exist.
func copyFile(t *testing.T, src, dst string) {
	t.Helper()

	content, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	if err := os.WriteFile(dst, content, 0o666); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
}

// The removal of a database removes its side files too, but not the side
// files of another database.
func TestRemoveDBRemovesTheSideFiles(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, name := range []string{
		"x.db",
		"x.db-journal",
		"x.db-wal",
		"x.db-shm",
		"y.db-journal",
	} {
		if err := os.WriteFile(name, []byte("data"), 0o666); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	if err := removeDB("x.db"); err != nil {
		t.Fatalf("remove x.db: %v", err)
	}

	for _, name := range []string{
		"x.db",
		"x.db-journal",
		"x.db-wal",
		"x.db-shm",
	} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s exists, want it to be gone", name)
		}
	}

	if _, err := os.Stat("y.db-journal"); err != nil {
		t.Errorf("stat y.db-journal: %v, want it to exist", err)
	}
}

// The removal of a database that does not exist succeeds.
func TestRemoveDBWithoutFiles(t *testing.T) {
	t.Chdir(t.TempDir())

	if err := removeDB("x.db"); err != nil {
		t.Fatalf("remove x.db: %v", err)
	}
}

// The check writes only the report to stdout: the logs of the database go to
// stderr.
func TestCheckWritesOnlyTheReportToStdout(t *testing.T) {
	original := slowQueryThreshold
	t.Cleanup(func() {
		slowQueryThreshold = original
	})
	// Every query is slower than the threshold, so GORM logs every query as
	// slow.
	slowQueryThreshold = time.Nanosecond

	newV010DBWithTheme(t)

	var stdout, stderr bytes.Buffer
	if code := runCheck(context.Background(), &stdout, &stderr); code != 0 {
		t.Fatalf("run check: exit code = %d, want 0; stderr: %s", code, stderr.String())
	}

	decoder := json.NewDecoder(bytes.NewReader(stdout.Bytes()))
	var report checkReport
	if err := decoder.Decode(&report); err != nil {
		t.Fatalf("decode the report %q: %v", stdout.String(), err)
	}
	if !report.Passed {
		t.Errorf("report passed = false, want true; failures: %v", report.Failures)
	}

	// Nothing follows the report in stdout.
	var rest json.RawMessage
	if err := decoder.Decode(&rest); !errors.Is(err, io.EOF) {
		t.Errorf("the rest of stdout = %q, want the end of the output; err = %v", rest, err)
	}

	if !strings.Contains(stderr.String(), "SLOW SQL") {
		t.Errorf("stderr = %q, want the slow queries", stderr.String())
	}
}

// The binary runs the check mode with the check argument: it writes the
// report to stdout, needs no secret and writes no .env file. The check takes
// no port.
func TestCheckArgument(t *testing.T) {
	if testing.Short() {
		t.Skip("the test builds the binary")
	}

	bin := filepath.Join(t.TempDir(), "umono")
	build := exec.Command("go", "build",
		"-ldflags", "-X github.com/umono-cms/umono.Version=0.11.3",
		"-o", bin, ".")
	var buildStdout, buildStderr bytes.Buffer
	build.Stdout = &buildStdout
	build.Stderr = &buildStderr
	if err := build.Run(); err != nil {
		t.Fatalf("build the binary: %v; stderr: %s", err, buildStderr.String())
	}

	project := t.TempDir()
	dir := project
	t.Chdir(project)
	newV010DB(t)

	if _, err := os.Stat(filepath.Join(dir, ".env")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(".env exists, want it to be absent: %v", err)
	}

	env := []string{}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "UMONO_SECRET=") {
			continue
		}
		env = append(env, kv)
	}

	// The running site uses the port: the check does not take it.
	env = append(env, "PORT="+portOf(localListener(t)))

	cmd := exec.Command(bin, "check")
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("run the binary: %v; stderr: %s", err, stderr.String())
	}

	report := decodeReport(t, &stdout)
	if report.Version != "0.11.3" {
		t.Errorf("report version = %q, want %q", report.Version, "0.11.3")
	}
	if !report.Passed {
		t.Errorf("report passed = false, want true; failures: %v", report.Failures)
	}
	if len(report.Failures) != 0 {
		t.Errorf("report failures = %v, want none", report.Failures)
	}

	if _, err := os.Stat(filepath.Join(dir, ".env")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf(".env exists, want it to be absent: %v", err)
	}

	assertNoCopy(t)
}

// The copy of the database is removed even when the check fails.
func TestCheckRemovesTheCopyWhenItFails(t *testing.T) {
	t.Chdir(t.TempDir())
	newV010DB(t)

	original := migrate
	t.Cleanup(func() {
		migrate = original
	})
	migrate = func(ctx context.Context, db *sql.DB) error {
		return errors.New("disk full")
	}

	var stdout, stderr bytes.Buffer
	if code := runCheck(context.Background(), &stdout, &stderr); code != 1 {
		t.Fatalf("run check: exit code = %d, want 1", code)
	}

	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want it to be empty", stdout.String())
	}
	if !strings.Contains(stderr.String(), "disk full") {
		t.Errorf("stderr = %q, want it to contain the error", stderr.String())
	}

	assertNoCopy(t)
}
