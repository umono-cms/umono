package middleware

import (
	"net/http"

	"github.com/umono-cms/umono/internal/handler"
)

// OnlyHTMX answers the requests that do not come from htmx with 404.
func OnlyHTMX(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("HX-Request") != "true" {
			handler.SendStatus(w, http.StatusNotFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}
