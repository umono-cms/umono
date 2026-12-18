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
	"strings"
	"testing"

	"github.com/umono-cms/umono"
	"github.com/umono-cms/umono/internal/migration"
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
