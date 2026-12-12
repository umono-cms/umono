// Package sqlite3 keeps the admin sessions in a SQLite database when
// SESSION_DRIVER is db. It is a copy of github.com/gofiber/storage/sqlite3
// v1.3.8 that opens the database with modernc.org/sqlite, SQLite translated
// to Go, instead of mattn/go-sqlite3, which compiles SQLite with CGO. Every
// release of gofiber/storage/sqlite3, v2 included, imports
// mattn/go-sqlite3.
//
// The copy differs from upstream in two places:
//   - The database/sql driver is modernc.org/sqlite (sqlite.DriverName).
//   - The DSN gets the settings that mattn/go-sqlite3 used by default
//     (sqlite.WithMattnDefaults). This one waits for a locked database
//     instead of failing at once.
//
// The table, its schema and the queries are unchanged, so a session database
// that mattn/go-sqlite3 wrote keeps its sessions. LICENSE is the license of
// gofiber/storage.
package sqlite3
