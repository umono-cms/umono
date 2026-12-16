package session

import (
	"database/sql"
	"errors"
	"time"

	"github.com/umono-cms/umono/internal/sqlite"
)

// createTable creates the table of the sessions. It is the table the
// sessions were kept in before this package, so a database of that time
// opens: k is the ID, v the data and e the expiry in Unix seconds. The
// records of that time cannot be read, so they are no sessions, and they are
// deleted once they expire.
var createTable = []string{
	`CREATE TABLE IF NOT EXISTS sessions (
		k  VARCHAR(64) PRIMARY KEY NOT NULL DEFAULT '',
		v  BLOB NOT NULL,
		e  BIGINT NOT NULL DEFAULT '0'
	)`,
	`CREATE INDEX IF NOT EXISTS e ON sessions (e)`,
}

// OpenDBStore returns a store that keeps the sessions in the SQLite database
// at path, and creates the database when it is missing. Expired sessions are
// deleted when it opens. secure sets the Secure attribute of the cookies.
func OpenDBStore(path string, secure bool) (*Store, error) {
	db, err := sql.Open(sqlite.DriverName, sqlite.WithMattnDefaults(path))
	if err != nil {
		return nil, err
	}
	for _, query := range createTable {
		if _, err := db.Exec(query); err != nil {
			db.Close()
			return nil, err
		}
	}
	store := newStore(&dbStorage{db: db}, secure)
	if err := store.storage.deleteExpired(store.now()); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

// dbStorage keeps the records in the table sessions.
type dbStorage struct {
	db *sql.DB
}

func (d *dbStorage) get(id string) (record, bool, error) {
	var (
		data    []byte
		expires int64
	)
	err := d.db.QueryRow(`SELECT v, e FROM sessions WHERE k = ?`, id).Scan(&data, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return record{}, false, nil
	}
	if err != nil {
		return record{}, false, err
	}
	return record{data: data, expires: time.Unix(expires, 0)}, true, nil
}

func (d *dbStorage) set(id string, r record) error {
	_, err := d.db.Exec(`INSERT OR REPLACE INTO sessions (k, v, e) VALUES (?, ?, ?)`, id, r.data, r.expires.Unix())
	return err
}

func (d *dbStorage) delete(id string) error {
	_, err := d.db.Exec(`DELETE FROM sessions WHERE k = ?`, id)
	return err
}

func (d *dbStorage) deleteExpired(now time.Time) error {
	_, err := d.db.Exec(`DELETE FROM sessions WHERE e <= ?`, now.Unix())
	return err
}

func (d *dbStorage) close() error {
	return d.db.Close()
}
