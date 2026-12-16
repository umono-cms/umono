package config

import (
	"os"

	"github.com/umono-cms/umono/internal/session"
)

// NewSessionStore returns the store of the admin sessions. With
// SESSION_DRIVER=db they are kept in ./session_storage.db, apart from
// umono.db, and outlive a restart; otherwise they are kept in memory. The
// session cookie is Secure when APP_ENV is prod.
func NewSessionStore() (*session.Store, error) {
	secure := os.Getenv("APP_ENV") == "prod"
	if os.Getenv("SESSION_DRIVER") == "db" {
		return session.OpenDBStore("./session_storage.db", secure)
	}
	return session.NewMemoryStore(secure), nil
}
