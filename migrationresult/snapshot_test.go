//go:build migrationresult

package migrationresult

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/umono-cms/umono/internal/release/releasetag"
	"github.com/umono-cms/umono/internal/sqlite"
)

// The normalization of the comparison. Everything that is not on this list
// is compared exactly, the IDs included (Migration, Result Comparison,
// decision 15). Every addition to the list is written here with its reason.
//
//   - In the datetime columns of the rows that the runs wrote, the format of
//     the value is compared, not the value: every run of digits becomes a
//     single 0. A change in the way the driver writes a time is still seen.
//     The rows that come from the fixture are not normalized.
//   - In .env, HASHED_USERNAME and HASHED_PASSWORD are compared by their key,
//     not their value: Umono hashes the credentials at its start with a new
//     salt every time.
//   - Files that do not persist are not compared: the session store
//     (session_storage.db and its side files). The logs of the runs are
//     written outside the directory.
//   - The rows of sqlite_master are compared sorted by type and name. The
//     content of every row, the CREATE statement, is compared exactly; only
//     the order of the rows is ignored. The AutoMigrate of v0.10.0 writes the
//     indexes of a table with more than one index (media, jobs) in a
//     different order at every setup from nothing. The baseline writes one of
//     these orders, and a binary that finds the tables of v0.10 does not run
//     the baseline, so in a path B that starts from an empty directory the
//     order changes from setup to setup. The order does not change how
//     SQLite behaves.
//   - The rootpage of sqlite_master is not compared. It is the page that the
//     table or the index starts on and follows the order in which they were
//     created, which the item above already ignores: in four setups of
//     v0.10.0 from nothing the indexes of jobs got different root pages.
//   - Of umono.db.previous, the update backup, only its presence is compared.
//     The new binary takes it right before the first change of the pending
//     migrations, so it holds the database before them, and that database is
//     what the two paths differ in by construction. In the starts that come
//     from a fixture the backup has to be the same in the two paths. In the
//     start from an empty directory every path has its own expectation:
//     path A has no backup, because the binary of this commit does not back
//     up an empty database, and path B has one when the release of the start
//     backs up its empty database or when a migration came after the start.

// sessionFiles are the files of the session store at the top of the
// directory of a run. The store is not persistent: it is compared by
// nothing.
var sessionFiles = map[string]bool{
	"session_storage.db":         true,
	"session_storage.db-journal": true,
	"session_storage.db-wal":     true,
	"session_storage.db-shm":     true,
}

// hashedEnvKeys are the keys of the .env file whose value is a hash of the
// credentials of the run. Umono hashes the credentials at its start with a
// new salt every time, so only the key of such a line is compared.
var hashedEnvKeys = map[string]bool{
	"HASHED_USERNAME": true,
	"HASHED_PASSWORD": true,
}

// digitsRegexp matches a run of digits in a value of a datetime column.
var digitsRegexp = regexp.MustCompile(`[0-9]+`)

// backupLine is the line of a snapshot that stands for the update backup of
// the database, umono.db.previous.
const backupLine = "file umono.db.previous"

// snapshot returns the lines that describe the directory with the given path
// dir after a run. The fixtureDB is the umono.db of the fixture the run
// started from, and it is empty for a run that started from an empty
// directory. The directory itself gives no line, every entry of it gives one
// or more lines, in the lexical order of the walk.
func snapshot(dir, fixtureDB string) ([]string, error) {
	lines := []string{}

	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)

		if rel == "." {
			return nil
		}

		if sessionFiles[rel] {
			return nil
		}

		if entry.IsDir() {
			lines = append(lines, "dir "+rel)
			return nil
		}

		if !entry.Type().IsRegular() {
			return fmt.Errorf("cannot compare %s: it is not a directory or a regular file", path)
		}

		switch rel {
		case ".env":
			env, err := envLines(path)
			if err != nil {
				return err
			}
			lines = append(lines, env...)
			return nil
		case "umono.db.previous":
			lines = append(lines, backupLine)
			return nil
		case "umono.db":
			db, err := dbLines(path, fixtureDB)
			if err != nil {
				return err
			}
			lines = append(lines, "file umono.db")
			for _, line := range db {
				lines = append(lines, "umono.db "+line)
			}
			return nil
		}

		sum, err := fileSum(path)
		if err != nil {
			return err
		}
		lines = append(lines, "file "+rel+" sha256 "+sum)

		return nil
	})
	if err != nil {
		return nil, err
	}

	return lines, nil
}

// withoutBackup returns the lines without the line of the update backup of
// the database, and reports whether they had it. The lines are not changed.
func withoutBackup(lines []string) ([]string, bool) {
	rest := make([]string, 0, len(lines))
	found := false

	for _, line := range lines {
		if line == backupLine {
			found = true
			continue
		}
		rest = append(rest, line)
	}

	return rest, found
}

// appliedMigrations returns the names of the migrations that the database at
// the given path path has applied, ordered by name. A database without the
// table of the applied migrations has applied none, and gives nil.
func appliedMigrations(path string) ([]string, error) {
	db, err := sql.Open(sqlite.DriverName, path)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	has, err := hasTable(db, "migrations")
	if err != nil {
		return nil, err
	}
	if !has {
		return nil, nil
	}

	rows, err := db.Query("SELECT name FROM migrations ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	names := []string{}
	for rows.Next() {
		var name sql.NullString
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name.String)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return names, nil
}

// firstWithoutEmptyBackup is the first version that does not back up an empty
// database. v0.11.0 does. v0.10 takes no backup at all.
var firstWithoutEmptyBackup = releasetag.Version{Major: 0, Minor: 11, Patch: 1}

// backupExpected reports whether path B of the start from an empty directory
// has the update backup of the database after the binary of this commit ran
// in it. The start is the version of the release that ran in path B first,
// before is the record of the applied migrations after that release ran, and
// after is the record of the applied migrations after the binary of this
// commit ran.
//
// v0.10 takes no backup, but it leaves tables without a record, which this
// commit backs up before it records the baseline. v0.11.0 backs up its own
// empty database at its first start. From v0.11.1 on there is a backup only
// when a migration came after the start, because this commit backs the
// database up before it.
func backupExpected(start releasetag.Version, before, after []string) bool {
	// The releases before v0.11.1 take the backup of their empty
	// database, or leave a database that the binary of this commit backs
	// up.
	if versionLess(start, firstWithoutEmptyBackup) {
		return true
	}

	// A migration that came after the start is pending, so the binary of
	// this commit takes the backup before it.
	for _, name := range after {
		if !slices.Contains(before, name) {
			return true
		}
	}

	return false
}

// envLines returns the lines that describe the .env file with the given path
// path. Every line of the file gives one line, and the value of the line
// whose key is HASHED_USERNAME or HASHED_PASSWORD is replaced by a marker:
// Umono hashes the credentials at its start with a new salt every time.
func envLines(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	parts := strings.Split(string(data), "\n")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}

	lines := make([]string, 0, len(parts))
	for _, part := range parts {
		key := part
		if index := strings.Index(part, "="); index >= 0 {
			key = part[:index]
		}
		if hashedEnvKeys[key] {
			lines = append(lines, "file .env "+key+"=<hash>")
			continue
		}
		lines = append(lines, "file .env "+part)
	}

	return lines, nil
}

// fileSum returns the SHA-256 of the content of the file with the given path
// path, as lowercase hexadecimal characters.
func fileSum(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}

	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:]), nil
}

// dbLines returns the lines that describe the database with the given path
// path. The fixtureDB is the umono.db of the fixture the run started from,
// and it is empty for a run that started from an empty directory. The lines
// are the rows of sqlite_master, and then the rows of every table of the
// database, in the order of the names of the tables.
func dbLines(path, fixtureDB string) ([]string, error) {
	db, err := sql.Open(sqlite.DriverName, path)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	lines := []string{}

	master, err := db.Query("SELECT type, name, tbl_name, quote(sql) FROM sqlite_master ORDER BY type, name")
	if err != nil {
		return nil, err
	}
	for master.Next() {
		var kind, name, table, stmt sql.NullString
		if err := master.Scan(&kind, &name, &table, &stmt); err != nil {
			master.Close()
			return nil, err
		}
		lines = append(lines, "master "+kind.String+" "+name.String+" "+table.String+" "+stmt.String)
	}
	if err := master.Err(); err != nil {
		master.Close()
		return nil, err
	}
	if err := master.Close(); err != nil {
		return nil, err
	}

	tables, err := db.Query("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name")
	if err != nil {
		return nil, err
	}
	names := []string{}
	for tables.Next() {
		var name sql.NullString
		if err := tables.Scan(&name); err != nil {
			tables.Close()
			return nil, err
		}
		names = append(names, name.String)
	}
	if err := tables.Err(); err != nil {
		tables.Close()
		return nil, err
	}
	if err := tables.Close(); err != nil {
		return nil, err
	}

	fixtureKeys, err := fixtureKeys(fixtureDB, names)
	if err != nil {
		return nil, err
	}

	for _, name := range names {
		tableLines, err := tableLines(db, name, fixtureKeys[name])
		if err != nil {
			return nil, err
		}
		lines = append(lines, tableLines...)
	}

	return lines, nil
}

// fixtureKeys returns the keys of the rows of every table of the fixture
// with the given path fixtureDB, for the tables with the given names. The
// fixture is read with a connection of its own, and a fixture without a path
// gives no keys at all.
func fixtureKeys(fixtureDB string, names []string) (map[string]map[string]bool, error) {
	keys := map[string]map[string]bool{}
	if fixtureDB == "" {
		return keys, nil
	}

	db, err := sql.Open(sqlite.DriverName, fixtureDB)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	for _, name := range names {
		// The fixture has to have the table, otherwise none of the rows
		// of the table comes from it.
		has, err := hasTable(db, name)
		if err != nil {
			return nil, err
		}
		if !has {
			continue
		}

		columns, pk, err := tableColumns(db, name)
		if err != nil {
			return nil, err
		}

		set := map[string]bool{}
		keyColumns := keyColumnNames(columns, pk)
		expressions := make([]string, 0, len(keyColumns))
		for _, column := range keyColumns {
			expressions = append(expressions, "quote(`"+column+"`)")
		}
		if len(expressions) == 0 {
			// The table has no primary key, so the key of its rows is
			// their rowid.
			expressions = append(expressions, "rowid")
		}
		rows, err := db.Query("SELECT " + strings.Join(expressions, ", ") + " FROM `" + name + "`")
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			values := make([]sql.NullString, len(expressions))
			targets := make([]any, len(values))
			for i := range values {
				targets[i] = &values[i]
			}
			if err := rows.Scan(targets...); err != nil {
				rows.Close()
				return nil, err
			}
			parts := make([]string, 0, len(values))
			for _, value := range values {
				parts = append(parts, value.String)
			}
			set[strings.Join(parts, ",")] = true
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		keys[name] = set
	}

	return keys, nil
}

// hasTable reports whether the database with the given connection db has the
// table with the given name name.
func hasTable(db *sql.DB, name string) (bool, error) {
	var count int
	err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?", name).Scan(&count)
	if err != nil {
		return false, err
	}

	return count > 0, nil
}

// tableLines returns the lines that describe the rows of the table with the
// given name name of the database with the given connection db. The keys
// hold the keys of the rows of the fixture, and a row whose key is in them
// comes from the fixture.
func tableLines(db *sql.DB, name string, keys map[string]bool) ([]string, error) {
	columns, pk, err := tableColumns(db, name)
	if err != nil {
		return nil, err
	}

	expressions := make([]string, 0, len(columns)*2)
	for _, column := range columns {
		expressions = append(expressions, "quote(`"+column.name+"`)", "typeof(`"+column.name+"`)")
	}
	expressions = append(expressions, "rowid")

	query := "SELECT " + strings.Join(expressions, ", ") + " FROM `" + name + "` ORDER BY rowid"
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	lines := []string{}
	for rows.Next() {
		values := make([]sql.NullString, len(columns)*2)
		targets := make([]any, len(values))
		for i := range values {
			targets[i] = &values[i]
		}
		var rowid sql.NullString
		targets = append(targets, &rowid)

		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}

		key := joinKey(values, columns, pk, rowid.String)
		fromFixture := keys[key]

		parts := make([]string, 0, len(columns))
		for i, column := range columns {
			quoted := values[i*2].String
			kind := values[i*2+1].String
			if !fromFixture && column.isDatetime() && kind == "text" {
				quoted = digitsRegexp.ReplaceAllString(quoted, "0")
			}
			parts = append(parts, column.name+"="+kind+":"+quoted)
		}

		lines = append(lines, "row "+name+" "+strings.Join(parts, " "))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return lines, nil
}

// column is a column of a table of the schema of a database.
type column struct {
	name     string
	declType string
	pk       int
}

// isDatetime reports whether the declared type of the column is datetime, in
// any case.
func (c column) isDatetime() bool {
	return strings.EqualFold(c.declType, "datetime")
}

// tableColumns returns the columns of the table with the given name name of
// the database with the given connection db, in the order of the table, and
// the number of the column of the primary key: the columns with a number
// greater than zero are the columns of the primary key, and they are ordered
// by their number. The table without a primary key column has the number 0.
func tableColumns(db *sql.DB, name string) ([]column, int, error) {
	rows, err := db.Query("PRAGMA table_info(`" + name + "`)")
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	columns := []column{}
	pk := 0
	for rows.Next() {
		var cid int
		var cname, declType string
		var notnull int
		var defaultValue sql.NullString
		var pkOrder int
		if err := rows.Scan(&cid, &cname, &declType, &notnull, &defaultValue, &pkOrder); err != nil {
			return nil, 0, err
		}
		columns = append(columns, column{name: cname, declType: declType, pk: pkOrder})
		if pkOrder > pk {
			pk = pkOrder
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	return columns, pk, nil
}

// keyColumnNames returns the names of the columns of the primary key of a
// table with the given columns, in the order of the primary key. A table
// without a primary key column has no name, and the key of its rows is their
// rowid.
func keyColumnNames(columns []column, pk int) []string {
	if pk == 0 {
		return nil
	}

	names := make([]string, pk)
	for _, column := range columns {
		if column.pk > 0 && column.pk <= pk {
			names[column.pk-1] = column.name
		}
	}

	return names
}

// joinKey returns the key of a row whose values are the given ones, in the
// order of the columns of the table, and whose rowid is the given one. The
// values are the quote of every column of the row, and the key of a table
// with a primary key is the quote of the columns of the primary key, joined
// by a comma. The key of a table without a primary key is its rowid.
func joinKey(values []sql.NullString, columns []column, pk int, rowid string) string {
	if pk == 0 {
		return rowid
	}

	parts := make([]string, pk)
	for i, column := range columns {
		if column.pk > 0 && column.pk <= pk {
			parts[column.pk-1] = values[i*2].String
		}
	}

	return strings.Join(parts, ",")
}

// compareSnapshots compares the lines of the snapshot a with the lines of
// the snapshot b. The result is empty when the lines are the same, in the
// same order. Otherwise the result is a report of the difference: the lines
// of a that b does not have, and then the lines of b that a does not have,
// at most fifty lines in all.
func compareSnapshots(a, b []string) string {
	if equalLines(a, b) {
		return ""
	}

	counts := map[string]int{}
	for _, line := range a {
		counts[line]++
	}
	for _, line := range b {
		counts[line]--
	}

	report := []string{}
	for _, line := range a {
		if counts[line] > 0 {
			report = append(report, "A: "+line)
			counts[line]--
		}
	}
	for _, line := range b {
		if counts[line] < 0 {
			report = append(report, "B: "+line)
			counts[line]++
		}
	}

	if len(report) == 0 {
		// The lines are the same, but in another order.
		for i := range a {
			if i >= len(b) || a[i] != b[i] {
				return fmt.Sprintf("same lines in another order, first difference at line %d: A: %s B: %s", i+1, a[i], b[i])
			}
		}
		return ""
	}

	if len(report) > 50 {
		report = append(report[:50], "...")
	}

	return strings.Join(report, "\n")
}

// equalLines reports whether the lines a and b are the same, in the same
// order.
func equalLines(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
