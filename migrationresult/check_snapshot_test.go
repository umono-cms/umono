//go:build migrationresult

package migrationresult

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/umono-cms/umono/internal/sqlite"
)

// TestSnapshotFiles checks that snapshot describes the files of a directory:
// every line of the .env file gives one line, the value of the lines whose
// key is HASHED_USERNAME or HASHED_PASSWORD is replaced by a marker, the
// session store is not compared at all, only the presence of the backup of
// the database is compared, and every other file gives one line with its
// SHA-256.
func TestSnapshotFiles(t *testing.T) {
	dir := t.TempDir()

	env := "APP_ENV=\nHASHED_USERNAME=abc\nHASHED_PASSWORD=def\nUMONO_SECRET=s\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o644); err != nil {
		t.Fatalf("the .env file of %s could not be written: %v", dir, err)
	}

	if err := os.WriteFile(filepath.Join(dir, "session_storage.db"), []byte("session"), 0o644); err != nil {
		t.Fatalf("the session store of %s could not be written: %v", dir, err)
	}

	if err := os.WriteFile(filepath.Join(dir, "umono.db.previous"), []byte("backup"), 0o644); err != nil {
		t.Fatalf("the backup of the database of %s could not be written: %v", dir, err)
	}

	uploads := filepath.Join(dir, "uploads")
	if err := os.MkdirAll(uploads, 0o755); err != nil {
		t.Fatalf("the directory %s could not be made: %v", uploads, err)
	}
	if err := os.WriteFile(filepath.Join(uploads, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("the file %s could not be written: %v", filepath.Join(uploads, "a.txt"), err)
	}

	lines, err := snapshot(dir, "")
	if err != nil {
		t.Fatalf("the snapshot of %s could not be taken: %v", dir, err)
	}

	sum := sha256.Sum256([]byte("x"))

	want := []string{
		"file .env APP_ENV=",
		"file .env HASHED_USERNAME=<hash>",
		"file .env HASHED_PASSWORD=<hash>",
		"file .env UMONO_SECRET=s",
		"file umono.db.previous",
		"dir uploads",
		"file uploads/a.txt sha256 " + hex.EncodeToString(sum[:]),
	}

	if len(lines) != len(want) {
		t.Fatalf("the snapshot of %s has %d lines, want %d:\n%s", dir, len(lines), len(want), strings.Join(lines, "\n"))
	}
	for i, line := range want {
		if lines[i] != line {
			t.Errorf("the line %d of the snapshot of %s is %q, want %q", i, dir, lines[i], line)
		}
	}
}

// TestDBLinesNormalizesTheTimesOfTheRuns checks that dbLines normalizes the
// values of the datetime columns of the rows that the runs wrote, and only
// them: the rows that come from the fixture keep their values, and the rows
// that come from no fixture are normalized, even when they are the first
// ones.
func TestDBLinesNormalizesTheTimesOfTheRuns(t *testing.T) {
	tmp := t.TempDir()

	fixture := filepath.Join(tmp, "fixture.db")
	second := filepath.Join(tmp, "second.db")

	writeFixtureDB(t, fixture, false)
	writeFixtureDB(t, second, true)

	lines, err := dbLines(second, fixture)
	if err != nil {
		t.Fatalf("the lines of the database %s could not be read: %v", second, err)
	}

	want := []string{
		"row t id=integer:1 at=text:'2026-11-25 10:00:00.5+00:00' note=text:'a 1'",
		"row t id=integer:2 at=text:'0-0-0 0:0:0.0+0:0' note=text:'b 2'",
	}
	for _, line := range want {
		if !containsLine(lines, line) {
			t.Errorf("the lines of the database %s do not have the line %q:\n%s", second, line, strings.Join(lines, "\n"))
		}
	}

	lines, err = dbLines(second, "")
	if err != nil {
		t.Fatalf("the lines of the database %s could not be read without a fixture: %v", second, err)
	}

	want = []string{
		"row t id=integer:1 at=text:'0-0-0 0:0:0.0+0:0' note=text:'a 1'",
		"row t id=integer:2 at=text:'0-0-0 0:0:0.0+0:0' note=text:'b 2'",
	}
	for _, line := range want {
		if !containsLine(lines, line) {
			t.Errorf("the lines of the database %s without a fixture do not have the line %q:\n%s", second, line, strings.Join(lines, "\n"))
		}
	}

	master := false
	for _, line := range lines {
		if strings.HasPrefix(line, "master table t t 'CREATE TABLE t") {
			master = true
			break
		}
	}
	if !master {
		t.Errorf("the lines of the database %s do not have a line of the table t of sqlite_master:\n%s", second, strings.Join(lines, "\n"))
	}
}

// TestCompareSnapshots checks that compareSnapshots reports the lines that
// the two snapshots do not have in common, and that it tells the snapshots
// that hold the same lines in another order apart from the ones that hold
// other lines.
func TestCompareSnapshots(t *testing.T) {
	tests := []struct {
		name string
		a    []string
		b    []string
		want string
	}{
		{
			name: "the same lines",
			a:    []string{"x", "y"},
			b:    []string{"x", "y"},
			want: "",
		},
		{
			name: "another line",
			a:    []string{"x", "y"},
			b:    []string{"x", "z"},
			want: "A: y\nB: z",
		},
		{
			name: "the same lines in another order",
			a:    []string{"x", "y"},
			b:    []string{"y", "x"},
			want: "same lines in another order, first difference at line 1",
		},
		{
			name: "a line twice",
			a:    []string{"x", "x"},
			b:    []string{"x"},
			want: "A: x",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			report := compareSnapshots(test.a, test.b)

			if test.want == "" {
				if report != "" {
					t.Errorf("the report of the snapshots %v and %v is %q, want no report", test.a, test.b, report)
				}
				return
			}

			if test.want == "same lines in another order, first difference at line 1" {
				if !strings.HasPrefix(report, test.want) {
					t.Errorf("the report of the snapshots %v and %v is %q, want a report that starts with %q", test.a, test.b, report, test.want)
				}
				return
			}

			if report != test.want {
				t.Errorf("the report of the snapshots %v and %v is %q, want %q", test.a, test.b, report, test.want)
			}
		})
	}
}

// writeFixtureDB writes the database of a test of dbLines with the given path
// path. The database holds a table t with a row, and a second row when the
// second parameter is true.
func writeFixtureDB(t *testing.T, path string, second bool) {
	t.Helper()

	db, err := sql.Open(sqlite.DriverName, path)
	if err != nil {
		t.Fatalf("the database %s could not be opened: %v", path, err)
	}
	defer db.Close()

	if _, err := db.Exec("CREATE TABLE t (id integer PRIMARY KEY, at datetime, note text)"); err != nil {
		t.Fatalf("the table t of the database %s could not be made: %v", path, err)
	}

	if _, err := db.Exec("INSERT INTO t (id, at, note) VALUES (1, '2026-11-25 10:00:00.5+00:00', 'a 1')"); err != nil {
		t.Fatalf("the first row of the database %s could not be written: %v", path, err)
	}

	if second {
		if _, err := db.Exec("INSERT INTO t (id, at, note) VALUES (2, '2026-12-19 13:41:08.187249275+00:00', 'b 2')"); err != nil {
			t.Fatalf("the second row of the database %s could not be written: %v", path, err)
		}
	}
}

// containsLine reports whether the lines hold the line with the given text
// line.
func containsLine(lines []string, line string) bool {
	for _, candidate := range lines {
		if candidate == line {
			return true
		}
	}
	return false
}
