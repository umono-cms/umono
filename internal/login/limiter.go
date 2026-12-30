// Package login limits the attempts to sign in and recognizes the browsers
// that have signed in before, so an attack on the login does not keep the
// owner of the site out.
package login

import (
	"sync"
	"time"
)

const (
	// maxAttempts is how many attempts a full counter holds.
	maxAttempts = 10

	// refill is how long a counter takes to get one attempt back.
	refill = 6 * time.Second
)

// Limiter counts the attempts to sign in. A recognized browser has a counter
// of its own, the other browsers share one. The counters are in memory and
// start full with the process.
type Limiter struct {
	mu sync.Mutex

	// full holds when each counter is full again, by the ID of its browser;
	// the shared counter has the ID "". A counter that is not in the map is
	// full.
	full map[string]time.Time
}

// NewLimiter returns a limiter with all counters full.
func NewLimiter() *Limiter {
	return &Limiter{full: make(map[string]time.Time)}
}

// Take takes an attempt from the counter of the browser id, or from the
// shared counter when id is "". When the counter is empty it takes nothing and
// returns false with the time until an attempt comes back.
func (l *Limiter) Take(id string) (wait time.Duration, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()

	for key, t := range l.full {
		if !t.After(now) {
			delete(l.full, key)
		}
	}

	full, ok := l.full[id]
	if !ok {
		full = now
	}

	next := full.Add(refill)
	wait = next.Sub(now) - maxAttempts*refill
	if wait > 0 {
		return wait, false
	}

	l.full[id] = next
	return 0, true
}
