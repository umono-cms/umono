package middleware

import (
	"log"
	"net/http"

	"github.com/umono-cms/umono/internal/handler"
	"github.com/umono-cms/umono/internal/session"
)

// Logged lets through the requests that come with a session of the admin
// and sends the others to the login page.
func Logged(store *session.Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			admin, ok := isAdmin(w, r, store)
			if !ok {
				return
			}
			if !admin {
				SmartRedirect(w, r, "/admin/login")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Guest lets through the requests that come without a session of the admin
// and sends the others to the admin interface.
func Guest(store *session.Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			admin, ok := isAdmin(w, r, store)
			if !ok {
				return
			}
			if admin {
				SmartRedirect(w, r, "/admin")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// isAdmin reports whether r comes with a session of the admin. When the
// session cannot be read, it answers with 500 and ok is false.
func isAdmin(w http.ResponseWriter, r *http.Request, store *session.Store) (admin, ok bool) {
	_, admin, err := store.Username(handler.SessionID(r))
	if err != nil {
		log.Printf("error: read the session: %v", err)
		handler.SendStatus(w, http.StatusInternalServerError)
		return false, false
	}
	return admin, true
}
