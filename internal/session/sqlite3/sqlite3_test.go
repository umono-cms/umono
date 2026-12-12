package sqlite3

import (
	"bytes"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/sqlite"
)

// newTestStorage opens a storage in a temporary directory and closes it when
// the test ends.
func newTestStorage(t *testing.T, database string) *Storage {
	t.Helper()
	store := New(Config{Database: database, Table: "sessions"})
	t.Cleanup(func() { store.Close() })
	return store
}

// A session database that mattn/go-sqlite3 wrote keeps its table and its
// sessions.
func TestNewKeepsAnExistingDatabase(t *testing.T) {
	database := filepath.Join(t.TempDir(), "session_storage.db")

	// The table and the rows of mattn/go-sqlite3 are written with plain SQL,
	// as gofiber/storage/sqlite3 v1.3.8 created them.
	db, err := sql.Open(sqlite.DriverName, database)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for _, query := range []string{
		`CREATE TABLE sessions (
			k  VARCHAR(64) PRIMARY KEY NOT NULL DEFAULT '',
			v  BLOB NOT NULL,
			e  BIGINT NOT NULL DEFAULT '0'
		);`,
		`CREATE INDEX e ON sessions (e);`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatalf("create the table: %v", err)
		}
	}
	live := []byte{0x0e, 0xff, 0x81, 0x00, 'a', 'd', 'm', 'i', 'n'}
	insert := `INSERT INTO sessions (k, v, e) VALUES (?, ?, ?)`
	if _, err := db.Exec(insert, "live", live, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatalf("insert the live session: %v", err)
	}
	if _, err := db.Exec(insert, "expired", []byte("old"), time.Now().Add(-time.Hour).Unix()); err != nil {
		t.Fatalf("insert the expired session: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	store := newTestStorage(t, database)

	got, err := store.Get("live")
	if err != nil {
		t.Fatalf("get the live session: %v", err)
	}
	if !bytes.Equal(got, live) {
		t.Errorf("live session = %v, want %v", got, live)
	}
	got, err = store.Get("expired")
	if err != nil {
		t.Fatalf("get the expired session: %v", err)
	}
	if got != nil {
		t.Errorf("expired session = %v, want nil", got)
	}

	var n int
	if err := store.Conn().QueryRow(`SELECT count(*) FROM sessions`).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 2 {
		t.Errorf("rows = %d, want the 2 rows of mattn/go-sqlite3", n)
	}
}

// Sessions are written, read, expired and deleted.
func TestStorageSetGetDelete(t *testing.T) {
	store := newTestStorage(t, filepath.Join(t.TempDir(), "session_storage.db"))

	val := []byte{0xf5, 0x00, 0x01}
	if err := store.Set("a", val, 0); err != nil {
		t.Fatalf("set a: %v", err)
	}
	if err := store.Set("b", []byte("b"), time.Hour); err != nil {
		t.Fatalf("set b: %v", err)
	}
	if err := store.Set("c", []byte("c"), time.Nanosecond); err != nil {
		t.Fatalf("set c: %v", err)
	}

	for _, tt := range []struct {
		key  string
		want []byte
	}{
		{"a", val},
		{"b", []byte("b")},
		{"c", nil},
		{"missing", nil},
	} {
		got, err := store.Get(tt.key)
		if err != nil {
			t.Fatalf("get %s: %v", tt.key, err)
		}
		if !bytes.Equal(got, tt.want) || (got == nil) != (tt.want == nil) {
			t.Errorf("get %s = %v, want %v", tt.key, got, tt.want)
		}
	}

	if err := store.Delete("a"); err != nil {
		t.Fatalf("delete a: %v", err)
	}
	if got, err := store.Get("a"); err != nil || got != nil {
		t.Errorf("get a after delete = %v, %v, want nil", got, err)
	}

	store.gc(time.Now())
	var n int
	if err := store.Conn().QueryRow(`SELECT count(*) FROM sessions`).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Errorf("rows after gc = %d, want only b", n)
	}
}

// The storage waits for a locked database as mattn/go-sqlite3 did.
func TestStorageWaitsForALockedDatabase(t *testing.T) {
	store := newTestStorage(t, filepath.Join(t.TempDir(), "session_storage.db"))

	var busyTimeout int
	if err := store.Conn().QueryRow("PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
		t.Fatalf("read busy_timeout: %v", err)
	}
	if busyTimeout != 5000 {
		t.Errorf("busy_timeout = %d, want 5000", busyTimeout)
	}
}
