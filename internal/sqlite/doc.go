// Package sqlite is the SQLite dialector of GORM. It is a copy of
// gorm.io/driver/sqlite v1.5.7 that opens the database with
// modernc.org/sqlite, SQLite translated to Go, instead of mattn/go-sqlite3,
// which compiles SQLite with CGO.
//
// gorm.io/driver/sqlite is not used because it imports mattn/go-sqlite3 even
// when it is given another driver, and so brings it into the build. A test
// checks that no package and no test of Umono depends on mattn/go-sqlite3.
//
// The copy differs from upstream in three places:
//   - The database/sql driver is modernc.org/sqlite, registered as "sqlite"
//     (DriverName).
//   - The DSN gets the settings that mattn/go-sqlite3 used by default
//     (WithMattnDefaults).
//   - Translate reads the code of a modernc.org/sqlite error.
//
// The migrator and the DDL parser are unchanged. LICENSE is the license of
// gorm.io/driver/sqlite.
package sqlite
