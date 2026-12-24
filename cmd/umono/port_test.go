package main

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

// setPortWait changes portWait for the test.
func setPortWait(t *testing.T, wait time.Duration) {
	t.Helper()

	old := portWait
	portWait = wait
	t.Cleanup(func() { portWait = old })
}

// portOf returns the port of ln.
func portOf(ln net.Listener) string {
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}

// TestTakePortWaitsForAPortInUse: a port that becomes free during the wait
// is taken.
func TestTakePortWaitsForAPortInUse(t *testing.T) {
	setPortWait(t, 30*time.Second)

	old := localListener(t)
	port := portOf(old)

	timer := time.AfterFunc(3*portRetryInterval, func() { old.Close() })
	defer timer.Stop()

	ln, err := takePort(port)
	if err != nil {
		t.Fatalf("takePort: %v", err)
	}
	defer ln.Close()

	if got := portOf(ln); got != port {
		t.Errorf("the port is %s, want %s", got, port)
	}
}

// TestTakePortInUse: a port that stays in use is an error that names the
// port and tells to stop the process that uses it.
func TestTakePortInUse(t *testing.T) {
	setPortWait(t, 2*portRetryInterval)

	port := portOf(localListener(t))

	ln, err := takePort(port)
	if err == nil {
		ln.Close()
		t.Fatal("takePort returned no error, want a *portInUseError")
	}

	var inUse *portInUseError
	if !errors.As(err, &inUse) {
		t.Fatalf("takePort returned %v, want a *portInUseError", err)
	}

	for _, want := range []string{"port " + port + " is in use", "Stop the process"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error is %q, want it to hold %q", err, want)
		}
	}
}

// TestTakePortReturnsAnotherErrorAtOnce: an error that is not a port in use
// is not waited for.
func TestTakePortReturnsAnotherErrorAtOnce(t *testing.T) {
	setPortWait(t, 30*time.Second)

	start := time.Now()

	ln, err := takePort("99999")
	if err == nil {
		ln.Close()
		t.Fatal("takePort returned no error, want one for an invalid port")
	}

	var inUse *portInUseError
	if errors.As(err, &inUse) {
		t.Errorf("takePort returned %v, want another error than a *portInUseError", err)
	}

	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("takePort took %s, want it to return at once", took)
	}
}

// TestPortFromEnv: the port is PORT, 8999 without it.
func TestPortFromEnv(t *testing.T) {
	t.Setenv("PORT", "")
	if got := portFromEnv(); got != "8999" {
		t.Errorf("the port is %q, want %q", got, "8999")
	}

	t.Setenv("PORT", "9137")
	if got := portFromEnv(); got != "9137" {
		t.Errorf("the port is %q, want %q", got, "9137")
	}
}
