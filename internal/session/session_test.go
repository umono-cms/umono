package session

import (
	"bytes"
	"database/sql"
	"encoding/gob"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/sqlite"
)

// stores returns a store of each SESSION_DRIVER value, memory and db, with
// secure as the Secure attribute of their cookies.
func stores(t *testing.T, secure bool) map[string]*Store {
	t.Helper()

	db, err := OpenDBStore(filepath.Join(t.TempDir(), "session_storage.db"), secure)
	if err != nil {
		t.Fatalf("open the database store: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	return map[string]*Store{"memory": NewMemoryStore(secure), "db": db}
}

func TestLoginGivesANewID(t *testing.T) {
	for name, store := range stores(t, false) {
		t.Run(name, func(t *testing.T) {
			first, err := store.Login("", "admin")
			if err != nil {
				t.Fatalf("first login: %v", err)
			}
			second, err := store.Login(first.Value, "admin")
			if err != nil {
				t.Fatalf("second login: %v", err)
			}

			if second.Value == first.Value {
				t.Fatal("the second login kept the ID of the first")
			}
			if len(second.Value) != 64 {
				t.Errorf("ID %q has %d characters, want the 64 hex characters of 256 bits", second.Value, len(second.Value))
			}
			if _, ok, err := store.Username(first.Value); err != nil || ok {
				t.Errorf("session of the first login: ok = %v, err = %v, want it ended", ok, err)
			}
			if got, ok, err := store.Username(second.Value); err != nil || !ok || got != "admin" {
				t.Errorf("session of the second login: %q, ok = %v, err = %v, want admin", got, ok, err)
			}
		})
	}
}

func TestSessionEndsLifetimeAfterLogin(t *testing.T) {
	for name, store := range stores(t, false) {
		t.Run(name, func(t *testing.T) {
			start := time.Unix(1_800_000_000, 0)
			now := start
			store.now = func() time.Time { return now }

			cookie, err := store.Login("", "admin")
			if err != nil {
				t.Fatalf("login: %v", err)
			}

			// The requests in between do not extend the session.
			for _, after := range []time.Duration{time.Hour, Lifetime / 2, Lifetime - time.Second} {
				now = start.Add(after)
				if _, ok, err := store.Username(cookie.Value); err != nil || !ok {
					t.Fatalf("%v after the login: ok = %v, err = %v, want the session", after, ok, err)
				}
			}

			now = start.Add(Lifetime)
			if _, ok, err := store.Username(cookie.Value); err != nil || ok {
				t.Errorf("%v after the login: ok = %v, err = %v, want it expired", Lifetime, ok, err)
			}
		})
	}
}

func TestLogoutEndsTheSession(t *testing.T) {
	for name, store := range stores(t, false) {
		t.Run(name, func(t *testing.T) {
			cookie, err := store.Login("", "admin")
			if err != nil {
				t.Fatalf("login: %v", err)
			}
			removal, err := store.Logout(cookie.Value)
			if err != nil {
				t.Fatalf("logout: %v", err)
			}

			if _, ok, err := store.Username(cookie.Value); err != nil || ok {
				t.Errorf("session after the logout: ok = %v, err = %v, want it ended", ok, err)
			}
			if removal.Name != CookieName || removal.Value != "" || removal.MaxAge >= 0 || removal.Path != "/admin" {
				t.Errorf("logout cookie = %q, want an empty session_id on /admin that is removed", removal.String())
			}
		})
	}
}

func TestCookie(t *testing.T) {
	for _, secure := range []bool{false, true} {
		for name, store := range stores(t, secure) {
			cookie, err := store.Login("", "admin")
			if err != nil {
				t.Fatalf("%s, secure %v: login: %v", name, secure, err)
			}
			removal, err := store.Logout(cookie.Value)
			if err != nil {
				t.Fatalf("%s, secure %v: logout: %v", name, secure, err)
			}

			if cookie.Name != CookieName || cookie.MaxAge != 259200 {
				t.Errorf("%s, secure %v: login cookie = %q, want session_id for 72 hours", name, secure, cookie.String())
			}
			for _, c := range []*http.Cookie{cookie, removal} {
				if c.Path != "/admin" || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Secure != secure {
					t.Errorf("%s, secure %v: cookie = %q, want HttpOnly, SameSite=Strict, Path=/admin and Secure %v", name, secure, c.String(), secure)
				}
			}
		}
	}
}

func TestExpiredSessionsAreDeleted(t *testing.T) {
	for name, store := range stores(t, false) {
		t.Run(name, func(t *testing.T) {
			start := time.Unix(1_800_000_000, 0)
			now := start
			store.now = func() time.Time { return now }

			old, err := store.Login("", "admin")
			if err != nil {
				t.Fatalf("first login: %v", err)
			}
			now = start.Add(Lifetime)
			if _, err := store.Login("", "admin"); err != nil {
				t.Fatalf("second login: %v", err)
			}

			if _, ok, err := store.storage.get(old.Value); err != nil || ok {
				t.Errorf("expired record: ok = %v, err = %v, want it deleted", ok, err)
			}
		})
	}
}

// TestDBStoreOpensAnOldDatabase opens a session database as Fiber wrote it:
// the same table, with Fiber's session data encoded with encoding/gob. Its
// sessions are no sessions and give no error, and the expired one is
// deleted.
func TestDBStoreOpensAnOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session_storage.db")
	db, err := sql.Open(sqlite.DriverName, path)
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

	fiberData := map[string]interface{}{"username": "admin"}
	var value bytes.Buffer
	if err := gob.NewEncoder(&value).Encode(&fiberData); err != nil {
		t.Fatalf("encode the session data: %v", err)
	}
	live := "0d2b1a7e-4c1f-4e8a-9b6d-3f2a1c5e7d90"
	expired := "7b9e4c2a-1d3f-4a6b-8c5e-2f1a0d9b8c7e"
	for id, expires := range map[string]time.Time{
		live:    time.Now().Add(time.Hour),
		expired: time.Now().Add(-time.Hour),
	} {
		if _, err := db.Exec(`INSERT INTO sessions (k, v, e) VALUES (?, ?, ?)`, id, value.Bytes(), expires.Unix()); err != nil {
			t.Fatalf("insert the session: %v", err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	store, err := OpenDBStore(path, false)
	if err != nil {
		t.Fatalf("open the old database: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	if _, ok, err := store.Username(live); err != nil || ok {
		t.Errorf("old session: ok = %v, err = %v, want no session and no error", ok, err)
	}
	if _, ok, err := store.storage.get(expired); err != nil || ok {
		t.Errorf("expired old record: ok = %v, err = %v, want it deleted", ok, err)
	}

	cookie, err := store.Login(live, "admin")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if got, ok, err := store.Username(cookie.Value); err != nil || !ok || got != "admin" {
		t.Errorf("new session: %q, ok = %v, err = %v, want admin", got, ok, err)
	}
}
