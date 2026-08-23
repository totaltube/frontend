package middlewares

import (
	"sync"
	"sync/atomic"
)

// InflightLimiter is a minimal immediate-acquire concurrency limiter with no
// queueing/backlog: TryAcquire either takes a slot right away or returns false
// (caller replies with an immediate 429). A limit of 0 means unlimited.
// It is the reusable primitive behind the search PoW pools (challenge
// generation, proof verification, search work).
type InflightLimiter struct {
	limit    int
	mu       sync.Mutex
	active   int
	rejected atomic.Uint64
}

func NewInflightLimiter(limit int) *InflightLimiter {
	if limit < 0 {
		limit = 0
	}
	return &InflightLimiter{limit: limit}
}

// TryAcquire takes a slot immediately if one is free. Callers must call
// Release exactly once when TryAcquire returns true.
func (l *InflightLimiter) TryAcquire() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.limit > 0 && l.active >= l.limit {
		l.rejected.Add(1)
		return false
	}
	l.active++
	return true
}

// Release frees one slot previously taken by TryAcquire.
func (l *InflightLimiter) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active > 0 {
		l.active--
	}
}

// Active returns the number of slots currently held.
func (l *InflightLimiter) Active() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.active
}

// Rejected returns the total number of rejected acquisitions.
func (l *InflightLimiter) Rejected() uint64 {
	return l.rejected.Load()
}
