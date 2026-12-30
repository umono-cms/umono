package config

import (
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/sqlite"
)

// With SESSION_DRIVER=db, the store opens the developer's existing
// ./session_storage.db, whose sessions Fiber wrote. Those sessions end once
// and give no error. The new sessions are kept in the file and outlive a
// restart.
func TestNewSessionStoreOpensTheExistingSessionDatabase(t *testing.T) {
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

	store, err := NewSessionStore()
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	if _, ok, err := store.Username("session-id"); err != nil || ok {
		t.Errorf("session Fiber wrote: ok = %v, err = %v, want none and no error", ok, err)
	}
	cookie := startSession(t, store)
	if err := store.Close(); err != nil {
		t.Fatalf("close the store: %v", err)
	}

	if _, err := os.Stat("session_storage.db"); err != nil {
		t.Fatalf("session database: %v", err)
	}
	restarted, err := NewSessionStore()
	if err != nil {
		t.Fatalf("NewSessionStore again: %v", err)
	}
	t.Cleanup(func() { restarted.Close() })
	if got, ok, err := restarted.Username(cookie.Value); err != nil || !ok || got != "admin" {
		t.Errorf("session after a restart: %q, ok = %v, err = %v, want admin", got, ok, err)
	}
}
