package migration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

// baselineOf returns the registered baseline.
func baselineOf(t *testing.T) migration {
	t.Helper()

	for _, m := range registered {
		if m.name == baselineName {
			return m
		}
	}

	t.Fatalf("migration %s is not registered", baselineName)
	return migration{}
}

// newV010DB returns a database in the state that v0.10 set up from nothing,
// without a record of the applied migrations: an empty database after the
// baseline, without the migrations table.
func newV010DB(t *testing.T) *sql.DB {
	t.Helper()

	db := newRunTestDB(t)
	if err := run(context.Background(), db, []migration{baselineOf(t)}, noBefore()); err != nil {
		t.Fatalf("run the baseline: %v", err)
	}
	if _, err := db.Exec("DROP TABLE migrations"); err != nil {
		t.Fatalf("drop the migrations table: %v", err)
	}

	return db
}

// rowsOf returns the rows of the query, each as its values separated by " | ".
func rowsOf(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()

	rows, err := db.Query(query)
	if err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		t.Fatalf("columns of %q: %v", query, err)
	}

	var out []string
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			t.Fatalf("scan %q: %v", query, err)
		}

		parts := make([]string, len(values))
		for i, value := range values {
			if b, ok := value.([]byte); ok {
				value = string(b)
			}
			parts[i] = fmt.Sprint(value)
		}
		out = append(out, strings.Join(parts, " | "))
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows of %q: %v", query, err)
	}

	return out
}

// snapshotOf returns the schema of the database without the migrations
// table, and the rows of every table of v0.10.
func snapshotOf(t *testing.T, db *sql.DB) []string {
	t.Helper()

	snapshot := rowsOf(t, db, "SELECT type, name, tbl_name, sql FROM sqlite_master WHERE tbl_name != 'migrations' ORDER BY name")
	for _, table := range v010Tables {
		for _, row := range rowsOf(t, db, "SELECT * FROM "+table.name+" ORDER BY rowid") {
			snapshot = append(snapshot, table.name+": "+row)
		}
	}

	return snapshot
}

// hasTable reports whether the database has the table.
func hasTable(t *testing.T, db *sql.DB, name string) bool {
	t.Helper()

	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", name).Scan(&count); err != nil {
		t.Fatalf("read the tables: %v", err)
	}

	return count > 0
}

// The baseline sets up the rows that v0.10 wrote to an empty database: the
// options of the migration of the global parameter lines and of the first
// fill of the page diagnostics, and the empty 404 system page with the ID 1
// and the date in the format of v0.10.
func TestBaselineSetsUpTheRowsOfV010(t *testing.T) {
	db := newRunTestDB(t)
	before := time.Now().Add(-time.Second)
	if err := run(context.Background(), db, []migration{baselineOf(t)}, noBefore()); err != nil {
		t.Fatalf("run the baseline: %v", err)
	}

	options := rowsOf(t, db, "SELECT id, key, value FROM options ORDER BY id")
	if want := []string{"1 | migration_global_param_line | done", "2 | page_diagnostics_filled | done"}; !slices.Equal(options, want) {
		t.Errorf("options = %q, want %q", options, want)
	}

	pages := rowsOf(t, db, "SELECT id, quote(name), slug, quote(content), typeof(enabled), enabled, contract_id, layout_id, system_key FROM pages")
	if want := []string{"1 | '' | _not-found | '' | integer | 1 | <nil> | <nil> | not_found"}; !slices.Equal(pages, want) {
		t.Errorf("pages = %q, want %q", pages, want)
	}

	var modified string
	if err := db.QueryRow("SELECT CAST(last_modified_at AS TEXT) FROM pages").Scan(&modified); err != nil {
		t.Fatalf("read the date of the 404 page: %v", err)
	}
	const timeFormat = "2006-01-02 15:04:05.999999999-07:00"
	date, err := time.Parse(timeFormat, modified)
	if err != nil {
		t.Fatalf("the date of the 404 page %q is not in the format of v0.10: %v", modified, err)
	}
	if date.Before(before) || date.After(time.Now().Add(time.Second)) {
		t.Errorf("the date of the 404 page = %v, want the time of the run", date)
	}
}

// Empty reports whether the database is empty: it has no table, or only the
// migrations table without a row. Any other table makes it not empty, and so
// does a row in the migrations table.
func TestEmpty(t *testing.T) {
	cases := []struct {
		name    string
		changes []string
		run     bool
		empty   bool
	}{
		{
			name:  "no table",
			empty: true,
		},
		{
			name:    "the migrations table without a row",
			changes: []string{createTable},
			empty:   true,
		},
		{
			name:    "the migrations table with a row",
			changes: []string{createTable, "INSERT INTO migrations (name) VALUES ('v0.11.0/0-baseline')"},
			empty:   false,
		},
		{
			name:    "a table without the migrations table",
			changes: []string{"CREATE TABLE options (id INTEGER PRIMARY KEY, key TEXT, value TEXT)"},
			empty:   false,
		},
		{
			name:    "the migrations table without a row and a table",
			changes: []string{createTable, "CREATE TABLE options (id INTEGER PRIMARY KEY, key TEXT, value TEXT)"},
			empty:   false,
		},
		{
			name:  "a database after a run",
			run:   true,
			empty: false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := newRunTestDB(t)
			ctx := context.Background()

			for _, change := range c.changes {
				if _, err := db.Exec(change); err != nil {
					t.Fatalf("%s: %v", change, err)
				}
			}

			if c.run {
				if err := Run(ctx, db); err != nil {
					t.Fatalf("run: %v", err)
				}
			}

			empty, err := Empty(ctx, db)
			if err != nil {
				t.Fatalf("Empty: %v", err)
			}
			if empty != c.empty {
				t.Errorf("Empty = %t, want %t", empty, c.empty)
			}
		})
	}
}

// Run applies every migration to an empty database, the baseline first, and
// a second Run changes nothing.
func TestRunAppliesEveryMigrationToAnEmptyDatabase(t *testing.T) {
	db := newRunTestDB(t)
	if err := Run(context.Background(), db); err != nil {
		t.Fatalf("run: %v", err)
	}

	want := make([]string, 0, len(registered))
	for _, m := range registered {
		want = append(want, m.name)
	}
	sort.Strings(want)
	if got := recordOf(t, db); !slices.Equal(got, want) {
		t.Fatalf("record = %q, want %q", got, want)
	}

	snapshot := snapshotOf(t, db)
	if err := Run(context.Background(), db); err != nil {
		t.Fatalf("run again: %v", err)
	}
	if got := recordOf(t, db); !slices.Equal(got, want) {
		t.Errorf("record after the second run = %q, want %q", got, want)
	}
	if got := snapshotOf(t, db); !slices.Equal(got, snapshot) {
		t.Errorf("the second run changed the database:\n got %q\nwant %q", got, snapshot)
	}
}

// A database of v0.10 without a record gets only the baseline in its record.
// The baseline does not run, and the schema and the rows stay as they were.
func TestAdoptRecordsTheBaselineOnADatabaseOfV010(t *testing.T) {
	db := newV010DB(t)
	if _, err := db.Exec("INSERT INTO pages (name, slug, content, enabled) VALUES ('About', 'about', '# About', 1)"); err != nil {
		t.Fatalf("insert a page: %v", err)
	}
	snapshot := snapshotOf(t, db)

	if err := adopt(context.Background(), db, noBefore()); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if got, want := recordOf(t, db), []string{baselineName}; !slices.Equal(got, want) {
		t.Errorf("record = %q, want %q", got, want)
	}
	if got := snapshotOf(t, db); !slices.Equal(got, snapshot) {
		t.Errorf("adopt changed the database:\n got %q\nwant %q", got, snapshot)
	}

	if err := Run(context.Background(), db); err != nil {
		t.Fatalf("run after adopt: %v", err)
	}
}

// A database of v0.10 without a record is backed up before the baseline is
// recorded: the backup sees a database without a migrations table and without
// any record in it. The backup is not called for a database that adopt does
// not change.
func TestAdoptBacksUpADatabaseOfV010BeforeTheBaseline(t *testing.T) {
	db := newV010DB(t)

	calls := 0
	before := func() error {
		calls++

		var tables int
		if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'migrations'").Scan(&tables); err != nil {
			t.Errorf("read the tables: %v", err)
			return err
		}
		if tables > 0 {
			var records int
			if err := db.QueryRow("SELECT COUNT(*) FROM migrations").Scan(&records); err != nil {
				t.Errorf("read the record of the migrations: %v", err)
				return err
			}
			if records != 0 {
				t.Errorf("the record of the migrations at the time of the backup: got %d rows, want %d", records, 0)
			}
		}

		return nil
	}

	if err := adopt(context.Background(), db, before); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if calls != 1 {
		t.Errorf("calls of the backup: got %d, want %d", calls, 1)
	}
	if got, want := recordOf(t, db), []string{baselineName}; !slices.Equal(got, want) {
		t.Errorf("record = %q, want %q", got, want)
	}
}

// An empty database is left as it is by adopt, so it is not backed up.
func TestAdoptDoesNotBackUpAnEmptyDatabase(t *testing.T) {
	db := newRunTestDB(t)

	calls := 0
	before := func() error {
		calls++
		return nil
	}

	if err := adopt(context.Background(), db, before); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if calls != 0 {
		t.Errorf("calls of the backup: got %d, want %d", calls, 0)
	}
}

// A database with a record is left as it is by adopt, so it is not backed up.
func TestAdoptDoesNotBackUpADatabaseWithARecord(t *testing.T) {
	db := newV010DB(t)
	insertRecord(t, db, "v0.11.0/1-other")

	calls := 0
	before := func() error {
		calls++
		return nil
	}

	if err := adopt(context.Background(), db, before); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if calls != 0 {
		t.Errorf("calls of the backup: got %d, want %d", calls, 0)
	}
}

// A database of v0.10 with an empty migrations table, as a development build
// of v0.11 before the baseline left it, gets only the baseline in its record.
func TestAdoptRecordsTheBaselineWithAnEmptyRecord(t *testing.T) {
	db := newV010DB(t)
	if _, err := db.Exec(createTable); err != nil {
		t.Fatalf("create the migrations table: %v", err)
	}

	if err := adopt(context.Background(), db, noBefore()); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if got, want := recordOf(t, db), []string{baselineName}; !slices.Equal(got, want) {
		t.Errorf("record = %q, want %q", got, want)
	}
}

// A database with a record is left as it is.
func TestAdoptLeavesADatabaseWithARecord(t *testing.T) {
	db := newV010DB(t)
	insertRecord(t, db, "v0.11.0/1-other")

	if err := adopt(context.Background(), db, noBefore()); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if got, want := recordOf(t, db), []string{"v0.11.0/1-other"}; !slices.Equal(got, want) {
		t.Errorf("record = %q, want %q", got, want)
	}
}

// A database without a table or a column of v0.10 is from an older version.
// Run refuses it with the page of the docs that tells how to move to v0.10,
// and changes nothing: it does not even create the migrations table.
func TestRunRefusesADatabaseBeforeV010(t *testing.T) {
	cases := []struct {
		name    string
		changes []string
		missing string
	}{
		{
			name:    "v0.9",
			changes: []string{"DROP TABLE site_contexts", "DROP TABLE favicons"},
			missing: "no table site_contexts",
		},
		{
			name:    "column",
			changes: []string{"DROP INDEX idx_pages_system_key", "ALTER TABLE pages DROP COLUMN system_key"},
			missing: "no column pages.system_key",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := newV010DB(t)
			for _, change := range c.changes {
				if _, err := db.Exec(change); err != nil {
					t.Fatalf("%s: %v", change, err)
				}
			}
			snapshot := rowsOf(t, db, "SELECT type, name, tbl_name, sql FROM sqlite_master ORDER BY name")

			err := Run(context.Background(), db)
			if err == nil {
				t.Fatal("run: want an error")
			}
			for _, want := range []string{"before v0.10", c.missing, "last patch of v0.10", beforeV010URL} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to contain %q", err, want)
				}
			}
			var refused *RefusedError
			if !errors.As(err, &refused) {
				t.Fatalf("error: got %v, want a *RefusedError", err)
			}
			if refused.Reason != ReasonOlderThanV010 {
				t.Fatalf("reason: got %q, want %q", refused.Reason, ReasonOlderThanV010)
			}

			if hasTable(t, db, "migrations") {
				t.Error("run created the migrations table")
			}
			if got := rowsOf(t, db, "SELECT type, name, tbl_name, sql FROM sqlite_master ORDER BY name"); !slices.Equal(got, snapshot) {
				t.Errorf("run changed the schema:\n got %q\nwant %q", got, snapshot)
			}
		})
	}
}
