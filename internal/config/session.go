package config

import (
	"os"

	"github.com/umono-cms/umono/internal/login"
	"github.com/umono-cms/umono/internal/session"
)

// NewSessionStore returns the store of the admin sessions. With
// SESSION_DRIVER=db they are kept in ./session_storage.db, apart from
// umono.db, and outlive a restart; otherwise they are kept in memory. The
// session cookie is Secure when APP_ENV is prod.
func NewSessionStore() (*session.Store, error) {
	secure := secureCookies()
	if os.Getenv("SESSION_DRIVER") == "db" {
		return session.OpenDBStore("./session_storage.db", secure)
	}
	return session.NewMemoryStore(secure), nil
}

// secureCookies reports whether the cookies of the admin interface are
// Secure: when APP_ENV is prod.
func secureCookies() bool {
	return os.Getenv("APP_ENV") == "prod"
}

// NewBrowsers returns what recognizes the browsers that have signed in. key
// signs their cookies, which are Secure when the session cookie is.
func NewBrowsers(key []byte) *login.Browsers {
	return login.NewBrowsers(key, secureCookies())
}
