package main

import (
	"net/http"
	"time"
)

// The time limits of the server. ReadTimeout and WriteTimeout are not set:
// they limit a whole request and a whole response, so they would cut the
// upload or the download of a large media file on a slow connection.
const (
	// readHeaderTimeout is the time a client has to send the request line
	// and the headers of a request. A connection that sends them slower is
	// closed, so a client cannot hold it open with headers it never finishes.
	readHeaderTimeout = 10 * time.Second

	// idleTimeout is the time a kept-alive connection waits for its next
	// request before it is closed. It covers the requests of a page and the
	// clicks in the admin interface.
	idleTimeout = 2 * time.Minute
)

// newServer returns the server of Umono on addr with its time limits.
func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}
}
