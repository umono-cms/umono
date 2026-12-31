package main

import (
	"net/http"
	"testing"
	"time"
)

// TestNewServerLimitsSlowAndIdleConnections checks that the server closes
// connections with slow requests and idle connections, but does not limit a
// whole response: that limit would cut the download of a large media file.
func TestNewServerLimitsSlowAndIdleConnections(t *testing.T) {
	server := newServer(":0", http.NotFoundHandler())

	if server.ReadHeaderTimeout <= 0 {
		t.Errorf("ReadHeaderTimeout = %v, want a limit", server.ReadHeaderTimeout)
	}
	if server.IdleTimeout <= 0 {
		t.Errorf("IdleTimeout = %v, want a limit", server.IdleTimeout)
	}
	if server.ReadTimeout != 10*time.Second {
		t.Errorf("ReadTimeout = %v, want %v", server.ReadTimeout, 10*time.Second)
	}
	if server.WriteTimeout != 0 {
		t.Errorf("WriteTimeout = %v, want none", server.WriteTimeout)
	}
}
