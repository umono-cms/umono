package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"syscall"
	"time"

	"gorm.io/gorm"
)

// shutdownTimeout is how long the server waits for its open requests when
// an update restarts the process.
const shutdownTimeout = 30 * time.Second

// restartProcess shuts down srv, waiting up to shutdownTimeout for its open
// requests, closes db and replaces the process with binary through
// syscall.Exec, with args and env. The PID does not change, so .PID stays
// valid, and the listener and the update lock, which Go opens with
// O_CLOEXEC, are released by the exec. It returns only when the exec fails.
func restartProcess(srv *http.Server, db *gorm.DB, binary string, args, env []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("update: shut the server down: %v", err)
	}

	if sqlDB, err := db.DB(); err == nil {
		if err := sqlDB.Close(); err != nil {
			log.Printf("update: close the database: %v", err)
		}
	}

	return syscall.Exec(binary, args, env)
}

// serveUntilRestart serves app on srv and checks for updates until an
// update restarts the process. env is the environment Umono was started
// with: the new binary gets it, so that it reads .env itself as at a fresh
// start. When the exec fails, Umono exits with an error: the new binary is
// in place and .update-pending is written, so the next start runs it.
//
// The listener is opened before the update is confirmed: the update is
// confirmed only when the port listens, so that a start that cannot listen
// is rolled back. confirm is called after the listener is open, and its
// error is logged, not returned: the site runs even when the confirmation
// of the update fails.
func serveUntilRestart(srv *http.Server, app *umonoApp, db *gorm.DB, env []string, confirm func() error) error {
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return err
	}

	if err := confirm(); err != nil {
		log.Printf("update: confirm the update: %v", err)
	}

	app.updateChecks.SetRestart(func(binary string) error {
		err := restartProcess(srv, db, binary, os.Args, env)
		log.Fatalf("update: start %s: %v", binary, err)

		return err
	})

	app.updateChecks.Start(context.Background())

	log.Printf("listening on %s", ln.Addr())

	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		// The update that shut the server down replaces the process, so
		// this never returns.
		select {}
	}

	return err
}
