package main

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"syscall"
	"time"
)

// portWait is how long a start of Umono waits for a port that is in use.
// umono restart starts the new process without waiting for the end of the
// old one. Only tests change it.
var portWait = 10 * time.Second

// portRetryInterval is the time between two tries to take a port in use.
const portRetryInterval = 100 * time.Millisecond

// portInUseError is the error of a start whose port is still in use after
// portWait.
type portInUseError struct {
	port string
}

// Error names the port and tells what to do.
func (e *portInUseError) Error() string {
	return fmt.Sprintf("port %s is in use. Stop the process that uses it, for example "+
		"a running Umono, then start Umono again", e.port)
}

// portFromEnv returns the port from PORT, 8999 when the variable is not set.
func portFromEnv() string {
	if port := os.Getenv("PORT"); port != "" {
		return port
	}
	return "8999"
}

// takePort listens on port. A port that is in use is tried again for
// portWait, then the error is a *portInUseError. Any other error is returned
// at once.
func takePort(port string) (net.Listener, error) {
	deadline := time.Now().Add(portWait)

	for waiting := false; ; time.Sleep(portRetryInterval) {
		ln, err := net.Listen("tcp", ":"+port)
		if !errors.Is(err, syscall.EADDRINUSE) {
			return ln, err
		}

		if !time.Now().Before(deadline) {
			return nil, &portInUseError{port: port}
		}

		if !waiting {
			waiting = true
			log.Printf("port %s is in use, waiting for it for up to %s", port, portWait)
		}
	}
}
