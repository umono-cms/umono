package config

import (
	"bytes"
	"database/sql"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/sqlite"
)

// With SESSION_DRIVER=db, the store reads the sessions of the developer's
// existing ./session_storage.db, which mattn/go-sqlite3 wrote.
func TestNewSessionStoreKeepsTheExistingSessionDatabase(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("APP_ENV", "dev")
	t.Setenv("SESSION_DRIVER", "db")

	// The table of gofiber/storage/sqlite3 v1.3.8 and a session are written
	// with plain SQL.
	db, err := sql.Open(sqlite.DriverName, "session_storage.db")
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
	val := []byte("the session of the admin")
	if _, err := db.Exec(`INSERT INTO sessions (k, v, e) VALUES (?, ?, ?)`,
		"session-id", val, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatalf("insert the session: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	store := NewSessionStore()
	if store.Storage == nil {
		t.Fatal("storage = nil, want the session database")
	}
	t.Cleanup(func() { store.Storage.Close() })

	got, err := store.Storage.Get("session-id")
	if err != nil {
		t.Fatalf("get the session: %v", err)
	}
	if !bytes.Equal(got, val) {
		t.Errorf("session = %q, want %q", got, val)
	}
}
