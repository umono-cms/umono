// Package sqlite is the SQLite dialector of GORM. It is a copy of
// gorm.io/driver/sqlite v1.5.7 that opens the database with
// modernc.org/sqlite, SQLite translated to Go, instead of mattn/go-sqlite3,
// which compiles SQLite with CGO.
//
// gorm.io/driver/sqlite imports mattn/go-sqlite3 even when it is given
// another driver, and GORM v1.31.0 and later require both of them in their
// go.mod. Neither can be used without mattn/go-sqlite3 in the module graph.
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
