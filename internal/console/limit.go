package console

import (
	"sync"
	"time"
)

// failLimiter refuses password attempts for the rest of a window once too
// many have failed in it, from one source address or in total. The per-source
// cap stops one client from locking the others out; the looser total cap
// bounds guessing spread over many addresses. An admitted attempt holds a slot
// until it ends, so concurrent attempts cannot pass a cap together. The maps
// hold at most total-cap entries, since no source is admitted past it.
type failLimiter struct {
	mu        sync.Mutex
	perSource int
	total     int
	window    time.Duration
	start     time.Time
	fails     map[string]int
	inFlight  map[string]int
	allFails  int
	allFlight int
}

func newFailLimiter(perSource, total int, window time.Duration) *failLimiter {
	return &failLimiter{perSource: perSource, total: total, window: window, fails: map[string]int{}, inFlight: map[string]int{}}
}

func (l *failLimiter) roll(now time.Time) {
	if now.Sub(l.start) >= l.window {
		l.start, l.allFails = now, 0
		clear(l.fails)
	}
}

// admit reserves a slot for one attempt from source; the caller must call done.
func (l *failLimiter) admit(now time.Time, source string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll(now)
	if l.allFails+l.allFlight >= l.total || l.fails[source]+l.inFlight[source] >= l.perSource {
		return false
	}
	l.inFlight[source]++
	l.allFlight++
	return true
}

// done releases the slot admit reserved and counts the attempt if it failed.
func (l *failLimiter) done(now time.Time, source string, failed bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.inFlight[source]--; l.inFlight[source] <= 0 {
		delete(l.inFlight, source)
	}
	l.allFlight--
	l.roll(now)
	if failed {
		l.fails[source]++
		l.allFails++
	}
}
