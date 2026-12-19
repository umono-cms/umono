package migration

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// noBefore is the hook of a run that changes nothing before the migrations:
// the hook of a run without a backup.
func noBefore() func() error {
	return func() error { return nil }
}

// newRunTestDB opens a database in a temporary directory for the test of the
// runner.
func newRunTestDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "umono.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() {
		db.Close()
	})

	return db
}

// runLog holds the names of the migrations that ran, in the order they ran.
type runLog []string

// migration returns a migration with the given name that appends the name to
// the log and changes nothing else.
func (l *runLog) migration(name string) migration {
	return migration{
		name: name,
		up: func(tx *sql.Tx) error {
			*l = append(*l, name)
			return nil
		},
	}
}

// replacing returns a migration with the given name that replaces the given
// migration, that appends the name to the log and that changes nothing else.
func (l *runLog) replacing(name, replaces string) migration {
	return migration{
		name:     name,
		replaces: replaces,
		up: func(tx *sql.Tx) error {
			*l = append(*l, name)
			return nil
		},
	}
}

// recordOf returns the names in the record of the applied migrations, sorted.
func recordOf(t *testing.T, db *sql.DB) []string {
	t.Helper()

	rows, err := db.Query("SELECT name FROM migrations ORDER BY name")
	if err != nil {
		t.Fatalf("read the migrations table: %v", err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("read the migrations table: %v", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the migrations table: %v", err)
	}

	return names
}

// insertRecord writes the given names to the record of the applied migrations.
func insertRecord(t *testing.T, db *sql.DB, names ...string) {
	t.Helper()

	if _, err := db.Exec(createTable); err != nil {
		t.Fatalf("create the migrations table: %v", err)
	}
	for _, name := range names {
		if _, err := db.Exec("INSERT INTO migrations (name) VALUES (?)", name); err != nil {
			t.Fatalf("insert %s: %v", name, err)
		}
	}
}

func TestRunCreatesTheRecordForAnEmptyList(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	if err := run(ctx, db, nil, noBefore()); err != nil {
		t.Fatalf("first run: got error %v, want no error", err)
	}
	if err := run(ctx, db, nil, noBefore()); err != nil {
		t.Fatalf("second run: got error %v, want no error", err)
	}

	got := recordOf(t, db)
	want := []string{}
	if !slices.Equal(got, want) {
		t.Fatalf("record: got %v, want %v", got, want)
	}
}

func TestRunSortsByVersionAndNumber(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	var log runLog
	list := []migration{
		log.migration("v0.12.0/10-a"),
		log.migration("v0.12.0/9-b"),
		log.migration("v0.11.1/0-c"),
		log.migration("v0.9.0/0-d"),
		log.migration("v0.10.0/0-e"),
	}

	if err := run(ctx, db, list, noBefore()); err != nil {
		t.Fatalf("run: got error %v, want no error", err)
	}

	wantLog := []string{
		"v0.9.0/0-d",
		"v0.10.0/0-e",
		"v0.11.1/0-c",
		"v0.12.0/9-b",
		"v0.12.0/10-a",
	}
	if got := []string(log); !slices.Equal(got, wantLog) {
		t.Fatalf("log: got %v, want %v", got, wantLog)
	}

	wantRecord := []string{
		"v0.10.0/0-e",
		"v0.11.1/0-c",
		"v0.12.0/10-a",
		"v0.12.0/9-b",
		"v0.9.0/0-d",
	}
	if got := recordOf(t, db); !slices.Equal(got, wantRecord) {
		t.Fatalf("record: got %v, want %v", got, wantRecord)
	}
}

func TestRunAppliesAMigrationOnce(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	var log runLog
	list := []migration{
		log.migration("v0.11.0/0-a"),
		log.migration("v0.11.0/1-b"),
	}

	if err := run(ctx, db, list, noBefore()); err != nil {
		t.Fatalf("first run: got error %v, want no error", err)
	}
	if err := run(ctx, db, list, noBefore()); err != nil {
		t.Fatalf("second run: got error %v, want no error", err)
	}

	wantLog := []string{"v0.11.0/0-a", "v0.11.0/1-b"}
	if got := []string(log); !slices.Equal(got, wantLog) {
		t.Fatalf("log: got %v, want %v", got, wantLog)
	}
}

func TestRunDoesNotRecordAFailedMigration(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	var log runLog
	failing := migration{
		name: "v0.11.0/1-b",
		up: func(tx *sql.Tx) error {
			if _, err := tx.Exec("CREATE TABLE b (id INTEGER)"); err != nil {
				return err
			}
			return errors.New("boom")
		},
	}
	list := []migration{
		log.migration("v0.11.0/0-a"),
		failing,
		log.migration("v0.11.0/2-c"),
	}

	err := run(ctx, db, list, noBefore())
	if err == nil {
		t.Fatalf("run: got no error, want an error")
	}
	if message := err.Error(); !strings.Contains(message, "v0.11.0/1-b") || !strings.Contains(message, "boom") {
		t.Fatalf("error: got %q, want it to contain %q and %q", message, "v0.11.0/1-b", "boom")
	}
	var failed *FailedError
	if !errors.As(err, &failed) {
		t.Fatalf("error: got %v, want a *FailedError", err)
	}
	if failed.Name != "v0.11.0/1-b" {
		t.Fatalf("name: got %q, want %q", failed.Name, "v0.11.0/1-b")
	}

	wantLog := []string{"v0.11.0/0-a"}
	if got := []string(log); !slices.Equal(got, wantLog) {
		t.Fatalf("log: got %v, want %v", got, wantLog)
	}

	wantRecord := []string{"v0.11.0/0-a"}
	if got := recordOf(t, db); !slices.Equal(got, wantRecord) {
		t.Fatalf("record: got %v, want %v", got, wantRecord)
	}

	var count int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'b'").Scan(&count); err != nil {
		t.Fatalf("read sqlite_master: %v", err)
	}
	if count != 0 {
		t.Fatalf("tables named b: got %d, want %d", count, 0)
	}
}

func TestRunRefusesAnUnknownName(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	insertRecord(t, db, "v0.11.0/0-a", "v0.13.0/0-new")

	var log runLog
	list := []migration{
		log.migration("v0.11.0/0-a"),
		log.migration("v0.12.0/0-b"),
	}

	err := run(ctx, db, list, noBefore())
	if err == nil {
		t.Fatalf("run: got no error, want an error")
	}
	if message := err.Error(); !strings.Contains(message, "v0.13.0/0-new") || !strings.Contains(message, "newer") {
		t.Fatalf("error: got %q, want it to contain %q and %q", message, "v0.13.0/0-new", "newer")
	}
	var refused *RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("error: got %v, want a *RefusedError", err)
	}
	if refused.Reason != ReasonUnknownName {
		t.Fatalf("reason: got %q, want %q", refused.Reason, ReasonUnknownName)
	}

	wantLog := []string{}
	if got := []string(log); !slices.Equal(got, wantLog) {
		t.Fatalf("log: got %v, want %v", got, wantLog)
	}

	wantRecord := []string{"v0.11.0/0-a", "v0.13.0/0-new"}
	if got := recordOf(t, db); !slices.Equal(got, wantRecord) {
		t.Fatalf("record: got %v, want %v", got, wantRecord)
	}
}

func TestRunRefusesASkippedName(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	insertRecord(t, db, "v0.11.0/0-a", "v0.12.0/0-b")

	var log runLog
	list := []migration{
		log.migration("v0.11.0/0-a"),
		log.migration("v0.11.1/0-c"),
		log.migration("v0.12.0/0-b"),
	}

	err := run(ctx, db, list, noBefore())
	if err == nil {
		t.Fatalf("run: got no error, want an error")
	}
	wantError := "v0.11.1/0-c is not applied, but v0.12.0/0-b, which comes after it, is"
	if message := err.Error(); message != wantError {
		t.Fatalf("error: got %q, want %q", message, wantError)
	}
	var refused *RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("error: got %v, want a *RefusedError", err)
	}
	if refused.Reason != ReasonSkippedName {
		t.Fatalf("reason: got %q, want %q", refused.Reason, ReasonSkippedName)
	}

	wantLog := []string{}
	if got := []string(log); !slices.Equal(got, wantLog) {
		t.Fatalf("log: got %v, want %v", got, wantLog)
	}

	wantRecord := []string{"v0.11.0/0-a", "v0.12.0/0-b"}
	if got := recordOf(t, db); !slices.Equal(got, wantRecord) {
		t.Fatalf("record: got %v, want %v", got, wantRecord)
	}
}

func TestRunRefusesSkippedNames(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	insertRecord(t, db, "v0.11.0/0-a", "v0.12.0/0-b")

	var log runLog
	list := []migration{
		log.migration("v0.11.0/0-a"),
		log.migration("v0.11.1/0-c"),
		log.migration("v0.11.1/1-d"),
		log.migration("v0.12.0/0-b"),
	}

	err := run(ctx, db, list, noBefore())
	if err == nil {
		t.Fatalf("run: got no error, want an error")
	}
	wantError := "v0.11.1/0-c, v0.11.1/1-d are not applied, but v0.12.0/0-b, which comes after them, is"
	if message := err.Error(); message != wantError {
		t.Fatalf("error: got %q, want %q", message, wantError)
	}
	var refused *RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("error: got %v, want a *RefusedError", err)
	}
	if refused.Reason != ReasonSkippedName {
		t.Fatalf("reason: got %q, want %q", refused.Reason, ReasonSkippedName)
	}

	wantLog := []string{}
	if got := []string(log); !slices.Equal(got, wantLog) {
		t.Fatalf("log: got %v, want %v", got, wantLog)
	}
}

func TestRunReplacingRunsInThePlaceOfTheOld(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	var log runLog
	list := []migration{
		log.migration("v0.11.0/0-z"),
		{
			name: "v0.11.0/1-a",
			up: func(tx *sql.Tx) error {
				return errors.New("a must not run")
			},
		},
		log.migration("v0.11.1/0-b"),
		log.replacing("v0.11.2/0-a-fix", "v0.11.0/1-a"),
	}

	if err := run(ctx, db, list, noBefore()); err != nil {
		t.Fatalf("run: got error %v, want no error", err)
	}

	wantLog := []string{
		"v0.11.0/0-z",
		"v0.11.2/0-a-fix",
		"v0.11.1/0-b",
	}
	if got := []string(log); !slices.Equal(got, wantLog) {
		t.Fatalf("log: got %v, want %v", got, wantLog)
	}

	wantRecord := []string{
		"v0.11.0/0-z",
		"v0.11.1/0-b",
		"v0.11.2/0-a-fix",
	}
	if got := recordOf(t, db); !slices.Equal(got, wantRecord) {
		t.Fatalf("record: got %v, want %v", got, wantRecord)
	}
}

func TestRunReplacingIsOnlyRecordedWhenTheOldIsApplied(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	insertRecord(t, db, "v0.11.0/0-z", "v0.11.0/1-a")

	var log runLog
	list := []migration{
		log.migration("v0.11.0/0-z"),
		{
			name: "v0.11.0/1-a",
			up: func(tx *sql.Tx) error {
				return errors.New("a must not run")
			},
		},
		log.migration("v0.11.1/0-b"),
		log.replacing("v0.11.2/0-a-fix", "v0.11.0/1-a"),
	}

	if err := run(ctx, db, list, noBefore()); err != nil {
		t.Fatalf("run: got error %v, want no error", err)
	}

	wantLog := []string{"v0.11.1/0-b"}
	if got := []string(log); !slices.Equal(got, wantLog) {
		t.Fatalf("log: got %v, want %v", got, wantLog)
	}

	wantRecord := []string{
		"v0.11.0/0-z",
		"v0.11.0/1-a",
		"v0.11.1/0-b",
		"v0.11.2/0-a-fix",
	}
	if got := recordOf(t, db); !slices.Equal(got, wantRecord) {
		t.Fatalf("record: got %v, want %v", got, wantRecord)
	}
}

func TestRunReplacedIsNotSkippedWhenTheReplacingIsApplied(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	insertRecord(t, db, "v0.11.0/0-z", "v0.11.2/0-a-fix", "v0.11.1/0-b")

	var log runLog
	list := []migration{
		log.migration("v0.11.0/0-z"),
		{
			name: "v0.11.0/1-a",
			up: func(tx *sql.Tx) error {
				return errors.New("a must not run")
			},
		},
		log.migration("v0.11.1/0-b"),
		log.replacing("v0.11.2/0-a-fix", "v0.11.0/1-a"),
	}

	if err := run(ctx, db, list, noBefore()); err != nil {
		t.Fatalf("run: got error %v, want no error", err)
	}

	wantLog := []string{}
	if got := []string(log); !slices.Equal(got, wantLog) {
		t.Fatalf("log: got %v, want %v", got, wantLog)
	}

	wantRecord := []string{
		"v0.11.0/0-z",
		"v0.11.1/0-b",
		"v0.11.2/0-a-fix",
	}
	if got := recordOf(t, db); !slices.Equal(got, wantRecord) {
		t.Fatalf("record: got %v, want %v", got, wantRecord)
	}
}

func TestRunReplacingIsSkipped(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	insertRecord(t, db, "v0.11.0/0-z", "v0.11.1/0-b")

	var log runLog
	list := []migration{
		log.migration("v0.11.0/0-z"),
		{
			name: "v0.11.0/1-a",
			up: func(tx *sql.Tx) error {
				return errors.New("a must not run")
			},
		},
		log.migration("v0.11.1/0-b"),
		log.replacing("v0.11.2/0-a-fix", "v0.11.0/1-a"),
	}

	err := run(ctx, db, list, noBefore())
	if err == nil {
		t.Fatalf("run: got no error, want an error")
	}
	wantError := "v0.11.2/0-a-fix is not applied, but v0.11.1/0-b, which comes after it, is"
	if message := err.Error(); message != wantError {
		t.Fatalf("error: got %q, want %q", message, wantError)
	}

	wantLog := []string{}
	if got := []string(log); !slices.Equal(got, wantLog) {
		t.Fatalf("log: got %v, want %v", got, wantLog)
	}
}

func TestRunReplacingAReplacing(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	insertRecord(t, db, "v0.11.0/0-z", "v0.11.2/0-a-fix")

	var log runLog
	list := []migration{
		log.migration("v0.11.0/0-z"),
		{
			name: "v0.11.0/1-a",
			up: func(tx *sql.Tx) error {
				return errors.New("a must not run")
			},
		},
		log.migration("v0.11.1/0-b"),
		{
			name:     "v0.11.2/0-a-fix",
			replaces: "v0.11.0/1-a",
			up: func(tx *sql.Tx) error {
				return errors.New("a-fix must not run")
			},
		},
		log.replacing("v0.11.3/0-a-fix-again", "v0.11.2/0-a-fix"),
	}

	if err := run(ctx, db, list, noBefore()); err != nil {
		t.Fatalf("run: got error %v, want no error", err)
	}

	wantLog := []string{"v0.11.1/0-b"}
	if got := []string(log); !slices.Equal(got, wantLog) {
		t.Fatalf("log: got %v, want %v", got, wantLog)
	}

	wantRecord := []string{
		"v0.11.0/0-z",
		"v0.11.1/0-b",
		"v0.11.2/0-a-fix",
		"v0.11.3/0-a-fix-again",
	}
	if got := recordOf(t, db); !slices.Equal(got, wantRecord) {
		t.Fatalf("record: got %v, want %v", got, wantRecord)
	}
}

// The backup runs once, before the first pending migration, and it sees the
// database as it was before the migrations.
func TestRunBackedUpCallsBackupOnceBeforeThePendingMigrations(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	var log runLog
	list := []migration{
		log.migration("v0.11.0/0-a"),
		log.migration("v0.11.1/0-b"),
	}

	calls := 0
	var seen []string
	backup := func(ctx context.Context) error {
		calls++
		seen = recordOf(t, db)
		return nil
	}

	before := backupOnce(ctx, backup)
	if err := run(ctx, db, list, before); err != nil {
		t.Fatalf("run: got error %v, want no error", err)
	}

	if calls != 1 {
		t.Fatalf("calls of the backup: got %d, want %d", calls, 1)
	}
	if want := []string{}; !slices.Equal(seen, want) {
		t.Fatalf("record at the time of the backup: got %v, want %v", seen, want)
	}

	wantLog := []string{"v0.11.0/0-a", "v0.11.1/0-b"}
	if got := []string(log); !slices.Equal(got, wantLog) {
		t.Fatalf("log: got %v, want %v", got, wantLog)
	}

	// The migrations are applied now, so a second run has nothing pending and
	// the backup is not called again.
	calls = 0
	before = backupOnce(ctx, backup)
	if err := run(ctx, db, list, before); err != nil {
		t.Fatalf("second run: got error %v, want no error", err)
	}
	if calls != 0 {
		t.Fatalf("calls of the backup in the second run: got %d, want %d", calls, 0)
	}
}

// A failing backup stops the run before it applies any migration.
func TestRunBackedUpDoesNotApplyWhenTheBackupFails(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	var log runLog
	list := []migration{
		log.migration("v0.11.0/0-a"),
		log.migration("v0.11.1/0-b"),
	}

	failure := errors.New("the backup failed")
	before := func() error { return failure }

	err := run(ctx, db, list, before)
	if err == nil {
		t.Fatalf("run: got no error, want an error")
	}
	if !errors.Is(err, failure) {
		t.Fatalf("error: got %v, want it to be %v", err, failure)
	}

	wantLog := []string{}
	if got := []string(log); !slices.Equal(got, wantLog) {
		t.Fatalf("log: got %v, want %v", got, wantLog)
	}

	wantRecord := []string{}
	if got := recordOf(t, db); !slices.Equal(got, wantRecord) {
		t.Fatalf("record: got %v, want %v", got, wantRecord)
	}
}

// A refused database is left alone, and the backup is not called.
func TestRunBackedUpDoesNotBackUpARefusedDatabase(t *testing.T) {
	db := newRunTestDB(t)
	ctx := context.Background()

	insertRecord(t, db, "v0.11.0/0-a", "v0.13.0/0-new")

	var log runLog
	list := []migration{
		log.migration("v0.11.0/0-a"),
		log.migration("v0.12.0/0-b"),
	}

	calls := 0
	before := func() error {
		calls++
		return nil
	}

	err := run(ctx, db, list, before)
	if err == nil {
		t.Fatalf("run: got no error, want an error")
	}
	var refused *RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("error: got %v, want a *RefusedError", err)
	}
	if refused.Reason != ReasonUnknownName {
		t.Fatalf("reason: got %q, want %q", refused.Reason, ReasonUnknownName)
	}
	if calls != 0 {
		t.Fatalf("calls of the backup: got %d, want %d", calls, 0)
	}

	wantLog := []string{}
	if got := []string(log); !slices.Equal(got, wantLog) {
		t.Fatalf("log: got %v, want %v", got, wantLog)
	}

	wantRecord := []string{"v0.11.0/0-a", "v0.13.0/0-new"}
	if got := recordOf(t, db); !slices.Equal(got, wantRecord) {
		t.Fatalf("record: got %v, want %v", got, wantRecord)
	}
}
