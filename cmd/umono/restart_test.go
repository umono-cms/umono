package main

import (
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/umono-cms/umono/internal/theme"
	"gorm.io/gorm"
)

// newRestartTestApp returns an app and the database it uses, for the tests
// of serveUntilRestart.
func newRestartTestApp(t *testing.T) (*umonoApp, *gorm.DB) {
	t.Helper()

	db, err := openDB("umono.db", io.Discard)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}

	app, err := newApp(db, newTestSecret(t), "", theme.RegistryURL)
	if err != nil {
		t.Fatalf("new app: %v", err)
	}

	return app, db
}

// freeAddr returns a local address that nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	return ln.Addr().String()
}

// TestServeUntilRestartConfirmsTheUpdateWhenThePortListens: the update is
// confirmed after the listener is open, and the server serves the port.
func TestServeUntilRestartConfirmsTheUpdateWhenThePortListens(t *testing.T) {
	t.Chdir(t.TempDir())

	app, db := newRestartTestApp(t)

	confirmed := make(chan struct{})

	addr := freeAddr(t)
	srv := newServer(addr, app)

	done := make(chan error, 1)
	go func() {
		done <- serveUntilRestart(srv, app, db, nil, func() error {
			close(confirmed)
			return nil
		})
	}()

	select {
	case <-confirmed:
	case err := <-done:
		t.Fatalf("serveUntilRestart returned %v before the confirmation", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the update was not confirmed")
	}

	// The server serves the port it listens on.
	resp, err := http.Get("http://" + addr + "/admin/login")
	if err != nil {
		t.Fatalf("get the login page: %v", err)
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("the status is %d, want %d", resp.StatusCode, http.StatusOK)
	}

	if err := srv.Close(); err != nil {
		t.Fatalf("close the server: %v", err)
	}
}

// TestServeUntilRestartDoesNotConfirmTheUpdateWhenThePortIsTaken: the
// update is not confirmed when the port cannot be listened on, so that the
// start is rolled back.
func TestServeUntilRestartDoesNotConfirmTheUpdateWhenThePortIsTaken(t *testing.T) {
	t.Chdir(t.TempDir())

	app, db := newRestartTestApp(t)

	// The port is taken by another listener.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	confirmed := false

	srv := newServer(ln.Addr().String(), app)

	err = serveUntilRestart(srv, app, db, nil, func() error {
		confirmed = true
		return nil
	})
	if err == nil {
		t.Fatal("serveUntilRestart returned nil, want the error of the listener")
	}

	if confirmed {
		t.Error("the update was confirmed, want it to wait for the rollback")
	}
}

// TestServeUntilRestartRunsWhenTheConfirmationFails: the site runs even
// when the confirmation of the update fails.
func TestServeUntilRestartRunsWhenTheConfirmationFails(t *testing.T) {
	t.Chdir(t.TempDir())

	app, db := newRestartTestApp(t)

	addr := freeAddr(t)
	srv := newServer(addr, app)

	done := make(chan error, 1)
	go func() {
		done <- serveUntilRestart(srv, app, db, nil, func() error {
			return errors.New("the marker cannot be removed")
		})
	}()

	// The server serves even though the confirmation failed.
	var resp *http.Response
	var err error
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err = http.Get("http://" + addr + "/admin/login")
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if resp == nil {
		t.Fatal("the server did not serve the port")
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("the status is %d, want %d", resp.StatusCode, http.StatusOK)
	}

	// The server was closed: serveUntilRestart does not return, because the
	// update that shuts the server down replaces the process.
	if err := srv.Close(); err != nil {
		t.Fatalf("close the server: %v", err)
	}

	select {
	case err := <-done:
		t.Fatalf("serveUntilRestart returned %v, want it to wait for the restart", err)
	case <-time.After(500 * time.Millisecond):
	}
}
