package config

import (
	"net/http"
	"testing"

	"github.com/umono-cms/umono/internal/session"
)

// startSession starts a session of admin in store and returns its cookie.
func startSession(t *testing.T, store *session.Store) *http.Cookie {
	t.Helper()

	cookie, err := store.Login("admin")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	return cookie
}

func TestNewSessionStoreCookieSecurity(t *testing.T) {
	t.Setenv("APP_ENV", "dev")
	t.Setenv("SESSION_DRIVER", "")

	store, err := NewSessionStore()
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	cookie := startSession(t, store)

	if !cookie.HttpOnly {
		t.Fatal("expected session cookie to be HTTP-only")
	}
	if cookie.Path != "/admin" {
		t.Fatalf("expected session cookie path /admin, got %q", cookie.Path)
	}
	if cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("expected session cookie SameSite strict, got %v", cookie.SameSite)
	}
	if cookie.Secure {
		t.Fatal("expected session cookie secure to be false outside prod")
	}
}

func TestNewSessionStoreCookieSecureInProd(t *testing.T) {
	t.Setenv("APP_ENV", "prod")
	t.Setenv("SESSION_DRIVER", "")

	store, err := NewSessionStore()
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}

	if !startSession(t, store).Secure {
		t.Fatal("expected session cookie secure to be true in prod")
	}
}

// Without SESSION_DRIVER=db the sessions are kept in memory: a store made
// again, as after a restart, does not have them.
func TestNewSessionStoreKeepsTheSessionsInMemory(t *testing.T) {
	t.Setenv("APP_ENV", "dev")
	t.Setenv("SESSION_DRIVER", "")

	store, err := NewSessionStore()
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	cookie := startSession(t, store)
	if _, ok, err := store.Username(cookie.Value); err != nil || !ok {
		t.Fatalf("session: ok = %v, err = %v, want it", ok, err)
	}

	restarted, err := NewSessionStore()
	if err != nil {
		t.Fatalf("NewSessionStore again: %v", err)
	}
	if _, ok, err := restarted.Username(cookie.Value); err != nil || ok {
		t.Errorf("session after a restart: ok = %v, err = %v, want none", ok, err)
	}
}
