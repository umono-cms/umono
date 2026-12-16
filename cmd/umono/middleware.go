package main

import (
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/umono-cms/umono/internal/handler"
)

// limitBody answers 413 to a request whose body is longer than limit before
// any handler runs, as Fiber's BodyLimit did. A body without a length is cut
// after limit bytes, and the handler that reads it answers 413. The part of
// the body the handler did not read is read after it, as Fiber read every
// body before its handler: net/http would close the connection with the body
// unread, and a client still sending it could lose the response.
func limitBody(limit int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > limit {
			handler.SendStatus(w, http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
		io.Copy(io.Discard, r.Body)
	})
}

// delayHTMX delays every htmx request by 400 milliseconds in development, so
// the loading states of the admin interface can be seen.
func delayHTMX(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("HX-Request") == "true" {
			time.Sleep(400 * time.Millisecond)
		}
		next.ServeHTTP(w, r)
	})
}

// dispatchAdmin passes the requests for /admin and the paths under it, as
// they were sent, to admin and every other request to site.
func dispatchAdmin(admin, site http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.EscapedPath()
		if path == "/admin" || strings.HasPrefix(path, "/admin/") {
			admin.ServeHTTP(w, r)
			return
		}
		site.ServeHTTP(w, r)
	})
}

// poweredBy sets X-Powered-By on every response.
func poweredBy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Powered-By", "Umono")
		next.ServeHTTP(w, r)
	})
}
