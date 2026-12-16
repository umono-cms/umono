package middleware

import (
	"net/http"

	"github.com/umono-cms/umono/internal/handler"
)

// SmartRedirect sends the request to url: an htmx request with 401 and
// HX-Redirect, which htmx follows, any other with 303.
func SmartRedirect(w http.ResponseWriter, r *http.Request, url string) {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", url)
		handler.SendStatus(w, http.StatusUnauthorized)
		return
	}
	handler.Redirect(w, url, http.StatusSeeOther)
}
