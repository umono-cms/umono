package main

import (
	"net/http"
	"testing"
)

// TestNewServerLimitsSlowAndIdleConnections checks that the server closes
// connections with slow headers and idle connections, but does not limit a
// whole request or response: those limits would cut the upload or the
// download of a large media file.
func TestNewServerLimitsSlowAndIdleConnections(t *testing.T) {
	server := newServer(":0", http.NotFoundHandler())

	if server.ReadHeaderTimeout <= 0 {
		t.Errorf("ReadHeaderTimeout = %v, want a limit", server.ReadHeaderTimeout)
	}
	if server.IdleTimeout <= 0 {
		t.Errorf("IdleTimeout = %v, want a limit", server.IdleTimeout)
	}
	if server.ReadTimeout != 0 {
		t.Errorf("ReadTimeout = %v, want none", server.ReadTimeout)
	}
	if server.WriteTimeout != 0 {
		t.Errorf("WriteTimeout = %v, want none", server.WriteTimeout)
	}
}
