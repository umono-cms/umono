package login

import (
	"testing"
	"testing/synctest"
	"time"
)

// TestLimiterAllowsTenAttemptsInARow checks that the limiter lets ten
// attempts through and then refuses the following ones until an attempt
// comes back.
func TestLimiterAllowsTenAttemptsInARow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewLimiter()

		for i := range maxAttempts {
			wait, ok := l.Take("")
			if !ok {
				t.Fatalf("attempt %d: ok = false, wait = %v, want the attempt to be allowed", i+1, wait)
			}
			if wait != 0 {
				t.Errorf("attempt %d: wait = %v, want 0 for an allowed attempt", i+1, wait)
			}
		}

		for i := range 20 {
			wait, ok := l.Take("")
			if ok {
				t.Fatalf("attempt %d after the counter is empty: ok = true, want it refused", maxAttempts+i+1)
			}
			if wait != 6*time.Second {
				t.Errorf("attempt %d after the counter is empty: wait = %v, want 6s", maxAttempts+i+1, wait)
			}
		}

		// One nanosecond before the next attempt comes back, the wait is
		// that one nanosecond.
		time.Sleep(6*time.Second - 1)

		wait, ok := l.Take("")
		if ok {
			t.Fatalf("attempt before the next one comes back: ok = true, want it refused")
		}
		if wait != time.Nanosecond {
			t.Errorf("attempt before the next one comes back: wait = %v, want 1ns", wait)
		}

		time.Sleep(1)

		wait, ok = l.Take("")
		if !ok {
			t.Fatalf("attempt after the next one came back: ok = false, wait = %v, want it allowed", wait)
		}
		if wait != 0 {
			t.Errorf("attempt after the next one came back: wait = %v, want 0", wait)
		}

		wait, ok = l.Take("")
		if ok {
			t.Fatalf("attempt after the counter is empty again: ok = true, want it refused")
		}
		if wait != 6*time.Second {
			t.Errorf("attempt after the counter is empty again: wait = %v, want 6s", wait)
		}
	})
}

// TestLimiterHoldsNoMoreThanTenAttempts checks that a counter that was
// emptied gives at most ten attempts after the time of an attempt, no
// matter how long the time between them is.
func TestLimiterHoldsNoMoreThanTenAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewLimiter()

		wait, ok := l.Take("")
		if !ok {
			t.Fatalf("first attempt: ok = false, wait = %v, want the attempt to be allowed", wait)
		}

		time.Sleep(time.Hour)

		for i := range maxAttempts {
			wait, ok := l.Take("")
			if !ok {
				t.Fatalf("attempt %d after an hour: ok = false, wait = %v, want the attempt to be allowed", i+1, wait)
			}
			if wait != 0 {
				t.Errorf("attempt %d after an hour: wait = %v, want 0 for an allowed attempt", i+1, wait)
			}
		}

		wait, ok = l.Take("")
		if ok {
			t.Fatalf("attempt %d after an hour: ok = true, want it refused", maxAttempts+1)
		}
		if wait != 6*time.Second {
			t.Errorf("attempt %d after an hour: wait = %v, want 6s", maxAttempts+1, wait)
		}
	})
}

// TestLimiterKeepsTheCountersApart checks that the counter of a known
// browser is not the shared counter of the unknown browsers.
func TestLimiterKeepsTheCountersApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewLimiter()

		// Empty the shared counter.
		for i := range maxAttempts {
			wait, ok := l.Take("")
			if !ok {
				t.Fatalf("shared attempt %d: ok = false, wait = %v, want the attempt to be allowed", i+1, wait)
			}
		}

		wait, ok := l.Take("")
		if ok {
			t.Fatalf("shared attempt %d: ok = true, want it refused", maxAttempts+1)
		}
		if wait != 6*time.Second {
			t.Errorf("shared attempt %d: wait = %v, want 6s", maxAttempts+1, wait)
		}

		// The counter of the known browser has its own attempts.
		for i := range maxAttempts {
			wait, ok := l.Take("a")
			if !ok {
				t.Fatalf("attempt %d of the browser a: ok = false, wait = %v, want the attempt to be allowed", i+1, wait)
			}
			if wait != 0 {
				t.Errorf("attempt %d of the browser a: wait = %v, want 0 for an allowed attempt", i+1, wait)
			}
		}

		wait, ok = l.Take("a")
		if ok {
			t.Fatalf("attempt %d of the browser a: ok = true, want it refused", maxAttempts+1)
		}
		if wait != 6*time.Second {
			t.Errorf("attempt %d of the browser a: wait = %v, want 6s", maxAttempts+1, wait)
		}

		// The counter of the other browser is untouched.
		wait, ok = l.Take("b")
		if !ok {
			t.Fatalf("first attempt of the browser b: ok = false, wait = %v, want the attempt to be allowed", wait)
		}
		if wait != 0 {
			t.Errorf("first attempt of the browser b: wait = %v, want 0 for an allowed attempt", wait)
		}
	})
}

// TestLimiterForgetsAFullCounter checks that the limiter does not keep
// the counters that are full again.
func TestLimiterForgetsAFullCounter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := NewLimiter()

		wait, ok := l.Take("a")
		if !ok {
			t.Fatalf("first attempt of the browser a: ok = false, wait = %v, want the attempt to be allowed", wait)
		}

		time.Sleep(6 * time.Second)

		wait, ok = l.Take("b")
		if !ok {
			t.Fatalf("first attempt of the browser b: ok = false, wait = %v, want the attempt to be allowed", wait)
		}

		if len(l.full) != 1 {
			t.Fatalf("the limiter holds %d counters (%v), want only the counter of the browser b", len(l.full), l.full)
		}
		if _, ok := l.full["b"]; !ok {
			t.Errorf("the limiter holds the counters %v, want only the counter of the browser b", l.full)
		}
	})
}
